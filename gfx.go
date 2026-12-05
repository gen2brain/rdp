// Copyright 2026 The casbin Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package rdp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"net"
	"sync"

	"github.com/gen2brain/rdp/bitmap"
	"github.com/gen2brain/rdp/clear"
	"github.com/gen2brain/rdp/core"
	"github.com/gen2brain/rdp/progressive"
	"github.com/gen2brain/rdp/zgfx"
)

// The graphics pipeline (MS-RDPEGFX) is how current Windows clients receive
// the screen: the server draws into surfaces with codecs (H.264 among them),
// caches and copies, and marks frames that the client acknowledges, which is
// also its flow control. It rides the Microsoft::Windows::RDS::Graphics dynamic
// channel and replaces the bitmap updates.

const gfxChannelName = "Microsoft::Windows::RDS::Graphics"

var (
	errShortPDU = errors.New("rdp: gfx pdu too short")
	errBadRect  = errors.New("rdp: gfx rectangle with its right or bottom edge before its left or top")
)

// RDPGFX_CMDID values (MS-RDPEGFX 2.2.1.5).
const (
	gfxCmdWireToSurface1   = 0x0001
	gfxCmdWireToSurface2   = 0x0002
	gfxCmdDeleteEncoding   = 0x0003
	gfxCmdSolidFill        = 0x0004
	gfxCmdSurfaceToSurface = 0x0005
	gfxCmdSurfaceToCache   = 0x0006
	gfxCmdCacheToSurface   = 0x0007
	gfxCmdEvictCache       = 0x0008
	gfxCmdCreateSurface    = 0x0009
	gfxCmdDeleteSurface    = 0x000A
	gfxCmdStartFrame       = 0x000B
	gfxCmdEndFrame         = 0x000C
	gfxCmdFrameAck         = 0x000D
	gfxCmdResetGraphics    = 0x000E
	gfxCmdMapSurface       = 0x000F
	gfxCmdCacheImportReply = 0x0011
	gfxCmdCapsAdvertise    = 0x0012
	gfxCmdCapsConfirm      = 0x0013
)

// Capability versions (MS-RDPEGFX 2.2.3).
const (
	gfxCapVersion8  = 0x00080004
	gfxCapVersion81 = 0x00080105
	gfxCapVersion10 = 0x000A0002
)

// RDPGFX_CODECID values (MS-RDPEGFX 2.2.1.4.1).
const (
	GFXCodecUncompressed = 0x0000
	GFXCodecCAVideo      = 0x0003
	GFXCodecClear        = 0x0008
	GFXCodecProgressive  = 0x0009
	GFXCodecPlanar       = 0x000A
	GFXCodecAVC420       = 0x000B
	GFXCodecAlpha        = 0x000C
	GFXCodecAVC444       = 0x000E
	GFXCodecAVC444v2     = 0x000F
)

// GFXHandler receives the graphics pipeline commands in order, with the codecs
// already decoded into Bitmap calls. The handler owns the surfaces and caches:
// the commands copy pixels between them, so it is the viewer that applies them.
type GFXHandler interface {
	ResetGraphics(width, height int)
	CreateSurface(id uint16, width, height int)
	DeleteSurface(id uint16)
	MapSurfaceToOutput(id uint16, x, y int)
	StartFrame(frameID uint32)
	// EndFrame marks the end of a frame. Unless the client was created with
	// manual acknowledgement, the client acknowledges the frame after it returns.
	EndFrame(frameID uint32)
	SolidFill(id uint16, rgba [4]byte, rects []image.Rectangle)
	SurfaceToSurface(src, dst uint16, rect image.Rectangle, points []image.Point)
	SurfaceToCache(id uint16, rect image.Rectangle, slot uint16)
	CacheToSurface(slot uint16, id uint16, points []image.Point)
	EvictCache(slot uint16)
	// Bitmap draws decoded, non-premultiplied RGBA pixels at rect. Pixels
	// with alpha 0 are not part of the bitmap and keep the surface's pixels.
	Bitmap(id uint16, rect image.Rectangle, rgba []byte)
	// StoreGlyph saves rect of the surface, as it is after drawing, in the
	// ClearCodec glyph cache under index.
	StoreGlyph(index uint16, id uint16, rect image.Rectangle)
	// DrawGlyph draws the glyph saved under index at rect. A glyph is a run
	// of pixels: the saved pixels are laid out again in rows of rect's width,
	// which may differ from the width they were saved with.
	DrawGlyph(index uint16, id uint16, rect image.Rectangle)
}

// GFXOptions configure the graphics pipeline.
type GFXOptions struct {
	// ManualAck leaves frame acknowledgement to the caller (AckFrame), so the
	// server is paced by how fast the viewer really draws.
	ManualAck bool
	// H264 creates a decoder for the H.264 stream of a surface; without it the server is not offered AVC420.
	H264 func() (H264Decoder, error)
}

// H264Decoder decodes the H.264 stream of one surface, one access unit at a time, without reordering.
type H264Decoder interface {
	Decode(data []byte) (*image.YCbCr, error)
	Close() error
}

// WithGFX enables the graphics pipeline with h receiving its commands. The
// server only uses it for a 32bpp session; otherwise bitmap updates continue.
func WithGFX(h GFXHandler, opts GFXOptions) Option {
	return func(c *Client) {
		c.gfx = &gfxState{dec: NewGFXDecoder(h), opts: opts, zgfx: zgfx.New()}
		c.gfx.dec.newH264 = opts.H264
	}
}

type gfxState struct {
	dec     *GFXDecoder
	opts    GFXOptions
	zgfx    *zgfx.Decompressor
	decoded uint32
}

// GFXDecoder turns decompressed graphics pipeline PDUs into handler calls,
// decoding every codec but H.264. A client uses one per connection; it can
// also replay PDUs recorded with OnGFXPDU.
type GFXDecoder struct {
	handler     GFXHandler
	clear       *clear.Decoder
	progressive *progressive.Decoder

	caps        uint32
	frameID     uint32
	unsupported map[uint16]int
	surfaces    map[uint16]int
	cached      map[uint16]int

	newH264 func() (H264Decoder, error)
	avcMu   sync.Mutex
	closed  bool
	avc     map[uint16]H264Decoder
	yuv444  map[uint16]*planes444
	rgba    []byte
}

const (
	gfxMaxSide    = 32766
	gfxMaxPixels  = 1 << 28
	gfxCacheSlots = 25600
	gfxCacheBytes = 100 << 20
)

var errGFXLimit = errors.New("rdp: the server asked for more graphics memory than the protocol allows")

func (d *GFXDecoder) reserve(budget map[uint16]int, key uint16, n, limit int) error {
	total := n
	for k, v := range budget {
		if k != key {
			total += v
		}
	}
	if total > limit {
		return errGFXLimit
	}
	budget[key] = n
	return nil
}

var crR, cbB, cbG, crG [256]int32

func init() {
	for i := range 256 {
		c := int32(i) - 128
		crR[i], cbB[i], cbG[i], crG[i] = (403*c)>>8, (475*c)>>8, 48*c, 120*c
	}
}

func clamp32(v int32) byte {
	if uint32(v) <= 255 {
		return byte(v)
	}
	if v < 0 {
		return 0
	}
	return 255
}

func rgbaRow(out, y, u, v []byte) {
	for i := range y {
		yy, cb, cr := int32(y[i]), u[i], v[i]
		o := out[i*4 : i*4+4 : i*4+4]
		o[0] = clamp32(yy + crR[cr])
		o[1] = clamp32(yy - (cbG[cb]+crG[cr])>>8)
		o[2] = clamp32(yy + cbB[cb])
		o[3] = 0xFF
	}
}

func rgbaRow420(out, y, u, v []byte, x0 int) {
	for i := range y {
		yy, cb, cr := int32(y[i]), u[(x0+i)/2], v[(x0+i)/2]
		o := out[i*4 : i*4+4 : i*4+4]
		o[0] = clamp32(yy + crR[cr])
		o[1] = clamp32(yy - (cbG[cb]+crG[cr])>>8)
		o[2] = clamp32(yy + cbB[cb])
		o[3] = 0xFF
	}
}

func (d *GFXDecoder) scratch(n int) []byte {
	if cap(d.rgba) < n {
		d.rgba = make([]byte, n)
	}
	return d.rgba[:n]
}

type planes444 struct {
	y, u, v []byte
	w, h    int
}

// NewGFXDecoder returns a decoder that calls h.
func NewGFXDecoder(h GFXHandler) *GFXDecoder {
	return &GFXDecoder{handler: h, clear: clear.NewDecoder(), progressive: progressive.NewDecoder()}
}

// Unsupported returns how many commands used codecs it could not decode, by
// codec ID.
func (d *GFXDecoder) Unsupported() map[uint16]int {
	return d.unsupported
}

// GFXActive reports whether the server has confirmed the graphics pipeline.
func (c *Client) GFXActive() bool {
	return c.gfx != nil && c.gfx.dec.caps != 0
}

// GFXUnsupported returns how many commands used codecs it could not decode, by codec ID.
func (c *Client) GFXUnsupported() map[uint16]int {
	if c.gfx == nil {
		return nil
	}
	return c.gfx.dec.Unsupported()
}

// gfxSendCaps advertises the capability sets once the server opens the
// channel: 8.0 and 8.1, and 10 with an H.264 decoder.
func (c *Client) gfxSendCaps() {
	type capSet struct{ version, flags uint32 }
	sets := []capSet{{gfxCapVersion8, 0}, {gfxCapVersion81, 0}}
	if c.gfx.opts.H264 != nil {
		sets = append(sets, capSet{gfxCapVersion10, 0})
	}
	w := core.NewWriter()
	w.WriteUint16LE(gfxCmdCapsAdvertise)
	w.WriteUint16LE(0)
	w.WriteUint32LE(uint32(8 + 2 + 12*len(sets)))
	w.WriteUint16LE(uint16(len(sets)))
	for _, s := range sets {
		w.WriteUint32LE(s.version)
		w.WriteUint32LE(4)
		w.WriteUint32LE(s.flags)
	}
	_ = c.dvcSend(gfxChannelName, w.Bytes())
}

// AckFrame acknowledges a frame the viewer has drawn. queueDepth is the number
// of frames still waiting to be drawn; the server slows down as it grows.
func (c *Client) AckFrame(frameID uint32, queueDepth uint32) error {
	if c.gfx == nil {
		return nil
	}
	c.gfx.decoded++
	w := core.NewWriter()
	w.WriteUint16LE(gfxCmdFrameAck)
	w.WriteUint16LE(0)
	w.WriteUint32LE(8 + 12)
	w.WriteUint32LE(queueDepth)
	w.WriteUint32LE(frameID)
	w.WriteUint32LE(c.gfx.decoded)
	return c.dvcSend(gfxChannelName, w.Bytes())
}

// handleGFX decompresses one channel message and dispatches the PDUs in it.
func (c *Client) handleGFX(data []byte) error {
	if c.gfx == nil {
		return nil
	}
	plain, err := c.gfx.zgfx.Decompress(data)
	if err != nil {
		return err
	}
	for len(plain) >= 8 {
		cmd := uint16(plain[0]) | uint16(plain[1])<<8
		length := int(uint32(plain[4]) | uint32(plain[5])<<8 | uint32(plain[6])<<16 | uint32(plain[7])<<24)
		if length < 8 || length > len(plain) {
			return fmt.Errorf("rdp: bad gfx pdu length %d", length)
		}
		if c.OnGFXPDU != nil {
			c.OnGFXPDU(plain[:length])
		}
		if err := c.gfx.dec.Decode(plain[:length]); err != nil {
			return err
		}
		if cmd == gfxCmdEndFrame && !c.gfx.opts.ManualAck && length >= 12 {
			frameID := uint32(plain[8]) | uint32(plain[9])<<8 | uint32(plain[10])<<16 | uint32(plain[11])<<24
			if err := c.AckFrame(frameID, 0); err != nil {
				return err
			}
		}
		plain = plain[length:]
	}
	return nil
}

// Decode handles one PDU, header included.
func (d *GFXDecoder) Decode(pdu []byte) error {
	if len(pdu) < 8 {
		return errShortPDU
	}
	cmd := uint16(pdu[0]) | uint16(pdu[1])<<8
	if err := d.pdu(cmd, pdu[8:]); err != nil {
		return fmt.Errorf("rdp: gfx command 0x%04x: %w", cmd, err)
	}
	return nil
}

func readRect16(r *core.Reader) (image.Rectangle, error) {
	var v [4]uint16
	for i := range v {
		x, err := r.ReadUint16LE()
		if err != nil {
			return image.Rectangle{}, err
		}
		v[i] = x
	}
	if v[2] < v[0] || v[3] < v[1] {
		return image.Rectangle{}, errBadRect
	}
	return image.Rect(int(v[0]), int(v[1]), int(v[2]), int(v[3])), nil
}

func readPoints(r *core.Reader, n int) ([]image.Point, error) {
	points := make([]image.Point, 0, n)
	for i := 0; i < n; i++ {
		x, err := r.ReadUint16LE()
		if err != nil {
			return nil, err
		}
		y, err := r.ReadUint16LE()
		if err != nil {
			return nil, err
		}
		points = append(points, image.Pt(int(x), int(y)))
	}
	return points, nil
}

func (d *GFXDecoder) pdu(cmd uint16, body []byte) error {
	h := d.handler
	r := core.NewReader(body)
	u16 := func() uint16 { v, _ := r.ReadUint16LE(); return v }
	u32 := func() uint32 { v, _ := r.ReadUint32LE(); return v }

	switch cmd {
	case gfxCmdCapsConfirm:
		if len(body) < 12 {
			return errShortPDU
		}
		d.caps = u32()
	case gfxCmdResetGraphics:
		if len(body) < 12 {
			return errShortPDU
		}
		w, hh := u32(), u32()
		if w > gfxMaxSide || hh > gfxMaxSide || int(w)*int(hh) > gfxMaxPixels {
			return errGFXLimit
		}
		d.closeH264(-1)
		d.surfaces, d.cached = map[uint16]int{}, map[uint16]int{}
		h.ResetGraphics(int(w), int(hh))
	case gfxCmdCreateSurface:
		if len(body) < 7 {
			return errShortPDU
		}
		id, w, hh := u16(), u16(), u16()
		if w > gfxMaxSide || hh > gfxMaxSide {
			return errGFXLimit
		}
		if d.surfaces == nil {
			d.surfaces = map[uint16]int{}
		}
		if err := d.reserve(d.surfaces, id, int(w)*int(hh), gfxMaxPixels); err != nil {
			return err
		}
		d.progressive.CreateSurface(id, int(w), int(hh))
		h.CreateSurface(id, int(w), int(hh))
	case gfxCmdDeleteSurface:
		if len(body) < 2 {
			return errShortPDU
		}
		id := u16()
		delete(d.surfaces, id)
		d.progressive.DeleteSurface(id)
		d.closeH264(int(id))
		h.DeleteSurface(id)
	case gfxCmdMapSurface:
		if len(body) < 12 {
			return errShortPDU
		}
		id := u16()
		u16()
		x, y := u32(), u32()
		h.MapSurfaceToOutput(id, int(x), int(y))
	case gfxCmdStartFrame:
		if len(body) < 8 {
			return errShortPDU
		}
		u32()
		d.frameID = u32()
		h.StartFrame(d.frameID)
	case gfxCmdEndFrame:
		if len(body) < 4 {
			return errShortPDU
		}
		h.EndFrame(u32())
	case gfxCmdSolidFill:
		if len(body) < 8 {
			return errShortPDU
		}
		id := u16()
		b, g, rr, _ := body[2], body[3], body[4], body[5]
		_ = r.Skip(4)
		n := int(u16())
		rects := make([]image.Rectangle, 0, n)
		for i := 0; i < n; i++ {
			rect, err := readRect16(r)
			if err != nil {
				return err
			}
			rects = append(rects, rect)
		}
		h.SolidFill(id, [4]byte{rr, g, b, 0xFF}, rects)
	case gfxCmdSurfaceToSurface:
		if len(body) < 14 {
			return errShortPDU
		}
		src, dst := u16(), u16()
		rect, err := readRect16(r)
		if err != nil {
			return err
		}
		points, err := readPoints(r, int(u16()))
		if err != nil {
			return err
		}
		h.SurfaceToSurface(src, dst, rect, points)
	case gfxCmdSurfaceToCache:
		if len(body) < 20 {
			return errShortPDU
		}
		id := u16()
		_ = r.Skip(8) // cacheKey
		slot := u16()
		rect, err := readRect16(r)
		if err != nil {
			return err
		}
		if slot == 0 || slot > gfxCacheSlots {
			return errGFXLimit
		}
		if d.cached == nil {
			d.cached = map[uint16]int{}
		}
		if err := d.reserve(d.cached, slot, rect.Dx()*rect.Dy()*4, gfxCacheBytes); err != nil {
			return err
		}
		h.SurfaceToCache(id, rect, slot)
	case gfxCmdCacheToSurface:
		if len(body) < 6 {
			return errShortPDU
		}
		slot, id := u16(), u16()
		if slot == 0 || slot > gfxCacheSlots {
			return errGFXLimit
		}
		points, err := readPoints(r, int(u16()))
		if err != nil {
			return err
		}
		h.CacheToSurface(slot, id, points)
	case gfxCmdEvictCache:
		if len(body) < 2 {
			return errShortPDU
		}
		slot := u16()
		delete(d.cached, slot)
		h.EvictCache(slot)
	case gfxCmdWireToSurface1:
		if len(body) < 17 {
			return errShortPDU
		}
		id, codec := u16(), u16()
		_ = r.Skip(1) // pixelFormat
		rect, err := readRect16(r)
		if err != nil {
			return err
		}
		n := int(u32())
		data, err := r.ReadBytes(n)
		if err != nil {
			return err
		}
		return d.wireToSurface(id, codec, rect, data)
	case gfxCmdWireToSurface2:
		if len(body) < 13 {
			return errShortPDU
		}
		id, codec := u16(), u16()
		_ = r.Skip(5) // codecContextId, pixelFormat
		data, err := r.ReadBytes(int(u32()))
		if err != nil {
			return err
		}
		if codec != GFXCodecProgressive {
			d.countUnsupported(codec)
			return nil
		}
		tiles, err := d.progressive.Decode(id, d.frameID, data)
		if err != nil {
			return err
		}
		for _, t := range tiles {
			h.Bitmap(id, t.Rect, t.RGBA)
		}
	case gfxCmdDeleteEncoding, gfxCmdCacheImportReply:
	}
	return nil
}

func (d *GFXDecoder) countUnsupported(codec uint16) {
	if d.unsupported == nil {
		d.unsupported = map[uint16]int{}
	}
	d.unsupported[codec]++
}

func (d *GFXDecoder) wireToSurface(id, codec uint16, rect image.Rectangle, data []byte) error {
	h := d.handler
	w, hh := rect.Dx(), rect.Dy()
	if w <= 0 || hh <= 0 || w > 8192 || hh > 8192 {
		return fmt.Errorf("bad destination %v", rect)
	}
	switch codec {
	case GFXCodecUncompressed:
		if len(data) < w*hh*4 {
			return errShortPDU
		}
		rgba := make([]byte, w*hh*4)
		for i := 0; i < w*hh; i++ {
			rgba[i*4] = data[i*4+2]
			rgba[i*4+1] = data[i*4+1]
			rgba[i*4+2] = data[i*4]
			rgba[i*4+3] = 0xFF
		}
		h.Bitmap(id, rect, rgba)
	case GFXCodecPlanar:
		rgba, err := bitmap.DecodePlanar(data, w, hh, false)
		if err != nil {
			return err
		}
		h.Bitmap(id, rect, rgba)
	case GFXCodecClear:
		res, err := d.clear.Decode(data, w, hh)
		if err != nil {
			return err
		}
		if res.DrawGlyph >= 0 {
			h.DrawGlyph(uint16(res.DrawGlyph), id, rect)
		}
		if res.RGBA != nil {
			h.Bitmap(id, rect, res.RGBA)
		}
		if res.StoreGlyph >= 0 {
			h.StoreGlyph(uint16(res.StoreGlyph), id, rect)
		}
	case GFXCodecAVC420:
		if d.newH264 == nil {
			d.countUnsupported(codec)
			return nil
		}
		return d.avc420(id, rect, data)
	case GFXCodecAVC444:
		if d.newH264 == nil {
			d.countUnsupported(codec)
			return nil
		}
		return d.avc444(id, rect, data)
	default:
		d.countUnsupported(codec)
	}
	return nil
}

// Close releases the H.264 decoders.
func (d *GFXDecoder) Close() error {
	d.avcMu.Lock()
	defer d.avcMu.Unlock()
	d.closed = true
	for sid, dec := range d.avc {
		_ = dec.Close()
		delete(d.avc, sid)
	}
	return nil
}

func (d *GFXDecoder) closeH264(id int) {
	d.avcMu.Lock()
	for sid, dec := range d.avc {
		if id < 0 || int(sid) == id {
			_ = dec.Close()
			delete(d.avc, sid)
		}
	}
	d.avcMu.Unlock()
	for sid := range d.yuv444 {
		if id < 0 || int(sid) == id {
			delete(d.yuv444, sid)
		}
	}
}

func parseAVC420(data []byte) ([]image.Rectangle, []byte, error) {
	if len(data) < 4 {
		return nil, nil, errShortPDU
	}
	n := int(binary.LittleEndian.Uint32(data))
	if n > 1<<12 || len(data) < 4+n*10 {
		return nil, nil, errShortPDU
	}
	regions := make([]image.Rectangle, n)
	for i := range regions {
		p := data[4+i*8:]
		left, top := binary.LittleEndian.Uint16(p), binary.LittleEndian.Uint16(p[2:])
		right, bottom := binary.LittleEndian.Uint16(p[4:]), binary.LittleEndian.Uint16(p[6:])
		if right < left || bottom < top {
			return nil, nil, errBadRect
		}
		regions[i] = image.Rect(int(left), int(top), int(right), int(bottom))
	}
	return regions, data[4+n*10:], nil
}

func (d *GFXDecoder) decodeH264(id uint16, stream []byte) (*image.YCbCr, error) {
	d.avcMu.Lock()
	defer d.avcMu.Unlock()
	if d.closed {
		return nil, net.ErrClosed
	}
	dec := d.avc[id]
	if dec == nil {
		var err error
		if dec, err = d.newH264(); err != nil {
			return nil, err
		}
		if d.avc == nil {
			d.avc = map[uint16]H264Decoder{}
		}
		d.avc[id] = dec
	}
	pic, err := dec.Decode(stream)
	if err == nil && pic != nil && !usable420(pic) {
		return nil, errBadH264Picture
	}
	return pic, err
}

var errBadH264Picture = errors.New("rdp: the H.264 decoder returned a picture that is not 4:2:0 at the origin")

func usable420(pic *image.YCbCr) bool {
	w, h := pic.Rect.Dx(), pic.Rect.Dy()
	cw, ch := (w+1)/2, (h+1)/2
	if pic.Rect.Min != (image.Point{}) || pic.SubsampleRatio != image.YCbCrSubsampleRatio420 || w == 0 || h == 0 {
		return false
	}
	return pic.YStride >= w && pic.CStride >= cw && len(pic.Y) >= (h-1)*pic.YStride+w &&
		len(pic.Cb) >= (ch-1)*pic.CStride+cw && len(pic.Cr) >= (ch-1)*pic.CStride+cw
}

func (d *GFXDecoder) avc420(id uint16, rect image.Rectangle, data []byte) error {
	regions, stream, err := parseAVC420(data)
	if err != nil {
		return err
	}
	pic, err := d.decodeH264(id, stream)
	if err != nil || pic == nil {
		return err
	}
	for _, r := range regions {
		r = r.Intersect(rect).Intersect(pic.Rect)
		if r.Empty() {
			continue
		}
		rgba := d.scratch(r.Dx() * r.Dy() * 4)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			yi, ci := y*pic.YStride, (y/2)*pic.CStride
			rgbaRow420(rgba[(y-r.Min.Y)*r.Dx()*4:], pic.Y[yi+r.Min.X:yi+r.Max.X], pic.Cb[ci:], pic.Cr[ci:], r.Min.X)
		}
		d.handler.Bitmap(id, r, rgba)
	}
	return nil
}

func yuvToRGBA(out []byte, y, u, v byte) {
	yy, cb, cr := int(y), int(u)-128, int(v)-128
	out[0] = clamp8(yy + (403*cr)>>8)
	out[1] = clamp8(yy - (48*cb+120*cr)>>8)
	out[2] = clamp8(yy + (475*cb)>>8)
	out[3] = 0xFF
}

func (d *GFXDecoder) planes(id uint16, w, h int) *planes444 {
	p := d.yuv444[id]
	if p == nil || p.w != w || p.h != h {
		p = &planes444{y: make([]byte, w*h), u: make([]byte, w*h), v: make([]byte, w*h), w: w, h: h}
		for i := range p.u {
			p.u[i], p.v[i] = 128, 128
		}
		if d.yuv444 == nil {
			d.yuv444 = map[uint16]*planes444{}
		}
		d.yuv444[id] = p
	}
	return p
}

func (d *GFXDecoder) avc444(id uint16, rect image.Rectangle, data []byte) error {
	if len(data) < 4 {
		return errShortPDU
	}
	info := binary.LittleEndian.Uint32(data)
	size, lc := int(info&0x3FFFFFFF), info>>30
	if lc == 3 || len(data) < 4+size {
		return errShortPDU
	}
	first, second := data[4:4+size], data[4+size:]
	var changed []image.Rectangle
	step := func(stream []byte, chroma bool) error {
		regions, bits, err := parseAVC420(stream)
		if err != nil {
			return err
		}
		pic, err := d.decodeH264(id, bits)
		if err != nil || pic == nil {
			return err
		}
		p := d.planes(id, pic.Rect.Dx(), pic.Rect.Dy())
		for _, r := range regions {
			r = r.Intersect(rect).Intersect(pic.Rect)
			if r.Empty() {
				continue
			}
			if chroma {
				p.chroma(pic, r)
			} else {
				p.luma(pic, r)
			}
			changed = append(changed, r)
		}
		return nil
	}
	switch lc {
	case 0:
		if err := step(first, false); err != nil {
			return err
		}
		if err := step(second, true); err != nil {
			return err
		}
	case 1:
		if err := step(first, false); err != nil {
			return err
		}
	case 2:
		if err := step(first, true); err != nil {
			return err
		}
	}
	p := d.yuv444[id]
	if p == nil {
		return nil
	}
	for _, r := range changed {
		r = r.Intersect(image.Rect(0, 0, p.w, p.h))
		if r.Empty() {
			continue
		}
		rgba := d.scratch(r.Dx() * r.Dy() * 4)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			a, b := y*p.w+r.Min.X, y*p.w+r.Max.X
			rgbaRow(rgba[(y-r.Min.Y)*r.Dx()*4:], p.y[a:b], p.u[a:b], p.v[a:b])
		}
		d.handler.Bitmap(id, r, rgba)
	}
	return nil
}

func (p *planes444) luma(pic *image.YCbCr, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i, ci := y*p.w, (y/2)*pic.CStride
		copy(p.y[i+r.Min.X:i+r.Max.X], pic.Y[y*pic.YStride+r.Min.X:])
		cb, cr, u, v := pic.Cb[ci:], pic.Cr[ci:], p.u[i:], p.v[i:]
		for x := r.Min.X; x < r.Max.X; x++ {
			u[x], v[x] = cb[x/2], cr[x/2]
		}
	}
}

func (p *planes444) chroma(aux *image.YCbCr, r image.Rectangle) {
	for ya := 0; ya < aux.Rect.Dy(); ya++ {
		block, line := ya/16, ya%16
		target, plane := 2*(block*8+line)+1, p.u
		if line >= 8 {
			target, plane = 2*(block*8+line-8)+1, p.v
		}
		if target < r.Min.Y || target >= r.Max.Y {
			continue
		}
		copy(plane[target*p.w+r.Min.X:target*p.w+r.Max.X], aux.Y[ya*aux.YStride+r.Min.X:])
	}
	for y := r.Min.Y &^ 1; y < r.Max.Y; y += 2 {
		if y < r.Min.Y {
			continue
		}
		ci, u, v := (y/2)*aux.CStride, p.u[y*p.w:], p.v[y*p.w:]
		cb, cr := aux.Cb[ci:], aux.Cr[ci:]
		for x := r.Min.X | 1; x < r.Max.X; x += 2 {
			u[x], v[x] = cb[x/2], cr[x/2]
		}
	}
}

func clamp8(v int) byte {
	return byte(min(max(v, 0), 255))
}
