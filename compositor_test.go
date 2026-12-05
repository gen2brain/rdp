package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"testing"
)

func at(c *Compositor, x, y int) []byte {
	pix, w, _ := c.Picture()

	return pix[(y*w+x)*4 : (y*w+x)*4+4]
}

func TestCompositor(t *testing.T) {
	c := NewCompositor()

	var frames []image.Rectangle

	c.OnFrame = func(r image.Rectangle) { frames = append(frames, r) }

	c.ResetGraphics(40, 30)
	c.CreateSurface(1, 20, 10)
	c.MapSurfaceToOutput(1, 10, 5)
	c.StartFrame(1)
	c.SolidFill(1, [4]byte{10, 20, 30, 255}, []image.Rectangle{image.Rect(0, 0, 20, 10), image.Rect(-5, -5, 100, 100)})
	c.SolidFill(1, [4]byte{200, 0, 0, 255}, []image.Rectangle{image.Rect(0, 0, 2, 2)})
	c.EndFrame(1)

	if len(frames) != 1 || frames[0] != image.Rect(10, 5, 30, 15) {
		t.Fatalf("frames %v", frames)
	}

	if !bytes.Equal(at(c, 10, 5), []byte{200, 0, 0, 255}) || !bytes.Equal(at(c, 29, 14), []byte{10, 20, 30, 255}) || at(c, 9, 5)[3] != 0 {
		t.Errorf("fill: %v %v %v", at(c, 10, 5), at(c, 29, 14), at(c, 9, 5))
	}

	c.SurfaceToSurface(1, 1, image.Rect(0, 0, 3, 3), []image.Point{{1, 1}, {18, 8}})
	c.SurfaceToCache(1, image.Rect(0, 0, 2, 1), 7)
	c.CacheToSurface(7, 1, []image.Point{{10, 0}})
	c.EvictCache(7)
	c.CacheToSurface(7, 1, []image.Point{{12, 0}})

	rgba := []byte{1, 2, 3, 255, 9, 9, 9, 0}
	c.Bitmap(1, image.Rect(5, 5, 7, 6), rgba)
	c.Bitmap(1, image.Rect(0, 0, 4, 4), rgba)
	c.EndFrame(2)

	for _, check := range []struct {
		x, y int
		want []byte
	}{
		{11, 6, []byte{200, 0, 0, 255}},
		{13, 8, []byte{10, 20, 30, 255}},
		{28, 13, []byte{200, 0, 0, 255}},
		{20, 5, []byte{200, 0, 0, 255}},
		{22, 5, []byte{10, 20, 30, 255}},
		{15, 10, []byte{1, 2, 3, 255}},
		{16, 10, []byte{10, 20, 30, 255}},
	} {
		if got := at(c, check.x, check.y); !bytes.Equal(got, check.want) {
			t.Errorf("pixel %d,%d is %v, want %v", check.x, check.y, got, check.want)
		}
	}

	c.CreateSurface(2, 4, 1)
	c.SolidFill(2, [4]byte{5, 5, 5, 255}, []image.Rectangle{image.Rect(0, 0, 2, 1)})
	c.SolidFill(2, [4]byte{6, 6, 6, 255}, []image.Rectangle{image.Rect(2, 0, 4, 1)})
	c.StoreGlyph(3, 2, image.Rect(0, 0, 4, 1))
	c.DrawGlyph(3, 1, image.Rect(0, 8, 2, 10))
	c.DrawGlyph(9, 1, image.Rect(0, 8, 2, 10))
	c.EndFrame(3)

	if !bytes.Equal(at(c, 10, 13), []byte{5, 5, 5, 255}) || !bytes.Equal(at(c, 10, 14), []byte{6, 6, 6, 255}) {
		t.Errorf("glyph run: %v %v", at(c, 10, 13), at(c, 10, 14))
	}

	c.DeleteSurface(1)
	c.SolidFill(1, [4]byte{}, []image.Rectangle{image.Rect(0, 0, 1, 1)})
	c.ResetGraphics(8, 8)

	if _, w, h := c.Picture(); w != 8 || h != 8 || len(c.surfaces) != 0 {
		t.Errorf("after reset %dx%d, %d surfaces", w, h, len(c.surfaces))
	}
}

type fakeH264 struct {
	pic    *image.YCbCr
	got    [][]byte
	closed bool
}

func (f *fakeH264) Decode(data []byte) (*image.YCbCr, error) {
	f.got = append(f.got, data)

	return f.pic, nil
}

func (f *fakeH264) Close() error {
	f.closed = true

	return nil
}

func TestAVC420(t *testing.T) {
	pic := image.NewYCbCr(image.Rect(0, 0, 32, 16), image.YCbCrSubsampleRatio420)
	for i := range pic.Y {
		pic.Y[i] = 100
	}

	for i := range pic.Cb {
		pic.Cb[i], pic.Cr[i] = 128, 228
	}

	var made []*fakeH264

	c := NewCompositor()
	c.ResetGraphics(32, 16)
	c.CreateSurface(4, 32, 16)
	c.MapSurfaceToOutput(4, 0, 0)

	d := NewGFXDecoder(c)
	d.newH264 = func() (H264Decoder, error) {
		f := &fakeH264{pic: pic}
		made = append(made, f)

		return f, nil
	}

	stream := []byte{0, 0, 0, 1, 0x65}
	meta := binary.LittleEndian.AppendUint32(nil, 2)

	for _, r := range [][4]uint16{{2, 2, 6, 4}, {30, 14, 40, 40}} {
		for _, v := range r {
			meta = binary.LittleEndian.AppendUint16(meta, v)
		}
	}

	meta = append(meta, 22, 100, 22, 100)

	for range 2 {
		if err := d.wireToSurface(4, GFXCodecAVC420, image.Rect(0, 0, 32, 16), append(meta, stream...)); err != nil {
			t.Fatal(err)
		}
	}

	c.EndFrame(1)

	if len(made) != 1 || len(made[0].got) != 2 || !bytes.Equal(made[0].got[0], stream) {
		t.Fatalf("decoders %d, streams %v", len(made), made[0].got)
	}

	want := []byte{255, (256*100 - 120*100) >> 8, 100, 255}
	if got := at(c, 2, 2); !bytes.Equal(got, want) || !bytes.Equal(at(c, 31, 15), want) {
		t.Errorf("converted %v and %v, want %v", got, at(c, 31, 15), want)
	}

	if at(c, 6, 4)[3] != 0 || at(c, 1, 1)[3] != 0 {
		t.Error("pixels outside the regions were drawn")
	}

	for _, bad := range [][]byte{{1, 0}, binary.LittleEndian.AppendUint32(nil, 3), binary.LittleEndian.AppendUint32(nil, 1<<20)} {
		if err := d.wireToSurface(4, GFXCodecAVC420, image.Rect(0, 0, 32, 16), bad); err == nil {
			t.Errorf("% x was accepted", bad)
		}
	}

	d.closeH264(4)

	if !made[0].closed || len(d.avc) != 0 {
		t.Error("the decoder of the surface was not closed")
	}

	d.newH264 = nil
	if err := d.wireToSurface(4, GFXCodecAVC420, image.Rect(0, 0, 32, 16), append(meta, stream...)); err != nil || d.Unsupported()[GFXCodecAVC420] != 1 {
		t.Errorf("without a decoder: %v %v", err, d.Unsupported())
	}
}

type queueH264 struct{ pics []*image.YCbCr }

func (q *queueH264) Decode([]byte) (*image.YCbCr, error) {
	pic := q.pics[0]
	q.pics = q.pics[1:]

	return pic, nil
}

func (q *queueH264) Close() error { return nil }

func split444(w, h int, y, u, v []byte) (*image.YCbCr, *image.YCbCr) {
	main := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	aux := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)

	copy(main.Y, y)

	for cy := range h / 2 {
		for cx := range w / 2 {
			main.Cb[cy*main.CStride+cx] = u[2*cy*w+2*cx]
			main.Cr[cy*main.CStride+cx] = v[2*cy*w+2*cx]
			aux.Cb[cy*aux.CStride+cx] = u[2*cy*w+2*cx+1]
			aux.Cr[cy*aux.CStride+cx] = v[2*cy*w+2*cx+1]
		}
	}

	for ya := range h {
		block, line := ya/16, ya%16
		src, row := u, 2*(block*8+line)+1

		if line >= 8 {
			src, row = v, 2*(block*8+line-8)+1
		}

		if row < h {
			copy(aux.Y[ya*aux.YStride:], src[row*w:(row+1)*w])
		}
	}

	return main, aux
}

func avc444PDU(lc uint32, regions ...[]image.Rectangle) []byte {
	stream := func(rs []image.Rectangle) []byte {
		out := binary.LittleEndian.AppendUint32(nil, uint32(len(rs)))
		for _, r := range rs {
			for _, v := range []int{r.Min.X, r.Min.Y, r.Max.X, r.Max.Y} {
				out = binary.LittleEndian.AppendUint16(out, uint16(v))
			}
		}

		for range rs {
			out = append(out, 22, 100)
		}

		return append(out, 0, 0, 0, 1, 0x65)
	}

	first := stream(regions[0])
	size := uint32(len(first))
	if lc == 2 {
		size = 0
	}

	out := binary.LittleEndian.AppendUint32(nil, size|lc<<30)
	out = append(out, first...)

	if len(regions) > 1 {
		out = append(out, stream(regions[1])...)
	}

	return out
}

func TestAVC444(t *testing.T) {
	const w, h = 48, 32

	y, u, v := make([]byte, w*h), make([]byte, w*h), make([]byte, w*h)
	for i := range y {
		y[i], u[i], v[i] = byte(i*7+3), byte(i*13+90), byte(i*29+40)
	}

	main, aux := split444(w, h, y, u, v)
	whole := []image.Rectangle{image.Rect(0, 0, w, h)}

	want := func(x, yy int) []byte {
		out := make([]byte, 4)
		yuvToRGBA(out, y[yy*w+x], u[yy*w+x], v[yy*w+x])

		return out
	}

	run := func(steps []*image.YCbCr, pdus ...[]byte) *Compositor {
		t.Helper()

		c := NewCompositor()
		c.ResetGraphics(w, h)
		c.CreateSurface(1, w, h)
		c.MapSurfaceToOutput(1, 0, 0)

		q := &queueH264{pics: steps}
		d := NewGFXDecoder(c)
		d.newH264 = func() (H264Decoder, error) { return q, nil }

		for _, pdu := range pdus {
			if err := d.wireToSurface(1, GFXCodecAVC444, image.Rect(0, 0, w, h), pdu); err != nil {
				t.Fatal(err)
			}
		}

		c.EndFrame(1)

		return c
	}

	both := run([]*image.YCbCr{main, aux}, avc444PDU(0, whole, whole))
	later := run([]*image.YCbCr{main, aux}, avc444PDU(1, whole), avc444PDU(2, whole))

	counted := avc444PDU(2, whole)
	binary.LittleEndian.PutUint32(counted, uint32(len(counted)-4)|2<<30)
	sized := run([]*image.YCbCr{main, aux}, avc444PDU(1, whole), counted)

	for yy := range h {
		for x := range w {
			if got := at(both, x, yy); !bytes.Equal(got, want(x, yy)) {
				t.Fatalf("LC 0: pixel %d,%d is %v, want %v", x, yy, got, want(x, yy))
			}

			if got := at(later, x, yy); !bytes.Equal(got, want(x, yy)) {
				t.Fatalf("LC 1 then 2: pixel %d,%d is %v, want %v", x, yy, got, want(x, yy))
			}

			if got := at(sized, x, yy); !bytes.Equal(got, want(x, yy)) {
				t.Fatalf("LC 2 with its size: pixel %d,%d is %v, want %v", x, yy, got, want(x, yy))
			}
		}
	}

	luma := run([]*image.YCbCr{main}, avc444PDU(1, whole))
	if got, odd := at(luma, 3, 3), want(3, 3); bytes.Equal(got, odd) {
		t.Error("luma alone already has the chroma of the auxiliary view")
	}

	partial := run([]*image.YCbCr{main, aux}, avc444PDU(1, whole), avc444PDU(2, []image.Rectangle{image.Rect(16, 0, 32, 16)}))
	if !bytes.Equal(at(partial, 17, 3), want(17, 3)) || bytes.Equal(at(partial, 3, 3), want(3, 3)) {
		t.Error("the chroma region mask was not applied")
	}

	for _, bad := range [][]byte{{1, 2}, binary.LittleEndian.AppendUint32(nil, 3<<30), binary.LittleEndian.AppendUint32(nil, 100)} {
		c := NewCompositor()
		d := NewGFXDecoder(c)
		d.newH264 = func() (H264Decoder, error) { return &queueH264{}, nil }

		if err := d.wireToSurface(1, GFXCodecAVC444, image.Rect(0, 0, w, h), bad); err == nil {
			t.Errorf("% x was accepted", bad)
		}
	}
}

func BenchmarkAVC444(b *testing.B) {
	const w, h = 1280, 720

	y, u, v := make([]byte, w*h), make([]byte, w*h), make([]byte, w*h)
	for i := range y {
		y[i], u[i], v[i] = byte(i*7+3), byte(i*13+90), byte(i*29+40)
	}

	main, aux := split444(w, h, y, u, v)
	whole := []image.Rectangle{image.Rect(0, 0, w, h)}
	pdu := avc444PDU(0, whole, whole)

	c := NewCompositor()
	c.ResetGraphics(w, h)
	c.CreateSurface(1, w, h)
	c.MapSurfaceToOutput(1, 0, 0)

	q := &queueH264{}
	d := NewGFXDecoder(c)
	d.newH264 = func() (H264Decoder, error) { return q, nil }

	b.SetBytes(w * h * 4)

	for i := 0; i < b.N; i++ {
		q.pics = append(q.pics[:0], main, aux)

		if err := d.wireToSurface(1, GFXCodecAVC444, image.Rect(0, 0, w, h), pdu); err != nil {
			b.Fatal(err)
		}

		c.EndFrame(1)
	}
}

func yuvToRGBA(out []byte, y, u, v byte) {
	clip := func(v int) byte { return byte(min(max(v, 0), 255)) }
	yy, cb, cr := 256*int(y), int(u)-128, int(v)-128
	out[0] = clip((yy + 403*cr) >> 8)
	out[1] = clip((yy - 48*cb - 120*cr) >> 8)
	out[2] = clip((yy + 475*cb) >> 8)
	out[3] = 0xFF
}

func TestGFXLimits(t *testing.T) {
	le16 := func(vs ...uint16) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint16(b, v)
		}
		return b
	}
	reset := func(w, h uint32) []byte {
		return binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, w), h), 0)
	}
	create := func(id, w, h uint16) []byte { return append(le16(id, w, h), 0) }
	toCache := func(slot uint16, rect [4]uint16) []byte {
		return append(le16(1, 0, 0, 0, 0, slot), le16(rect[0], rect[1], rect[2], rect[3])...)
	}

	c := NewCompositor()
	d := NewGFXDecoder(c)

	tests := []struct {
		name string
		cmd  uint16
		body []byte
		want error
	}{
		{"reset at the limit", gfxCmdResetGraphics, reset(gfxMaxSide, 100), nil},
		{"reset beyond the side limit", gfxCmdResetGraphics, reset(gfxMaxSide+1, 100), errGFXLimit},
		{"reset of 2^32-1 squared", gfxCmdResetGraphics, reset(0xFFFFFFFF, 0xFFFFFFFF), errGFXLimit},
		{"reset beyond the pixel budget", gfxCmdResetGraphics, reset(gfxMaxSide, gfxMaxSide), errGFXLimit},
		{"surface", gfxCmdCreateSurface, create(1, 1920, 1080), nil},
		{"surface beyond the side limit", gfxCmdCreateSurface, create(2, 0xFFFF, 10), errGFXLimit},
		{"surfaces beyond the pixel budget", gfxCmdCreateSurface, create(2, gfxMaxSide, gfxMaxSide), errGFXLimit},
		{"surface recreated with its own budget", gfxCmdCreateSurface, create(1, 1920, 1080), nil},
		{"cache slot 0", gfxCmdSurfaceToCache, toCache(0, [4]uint16{0, 0, 8, 8}), errGFXLimit},
		{"cache slot beyond the last", gfxCmdSurfaceToCache, toCache(gfxCacheSlots+1, [4]uint16{0, 0, 8, 8}), errGFXLimit},
		{"cache slot", gfxCmdSurfaceToCache, toCache(1, [4]uint16{0, 0, 1920, 1080}), nil},
		{"cache slot of 65535 squared", gfxCmdSurfaceToCache, toCache(3, [4]uint16{0, 0, 0xFFFF, 0xFFFF}), errGFXLimit},
		{"inverted rectangle", gfxCmdSurfaceToCache, toCache(2, [4]uint16{100, 0, 10, 8}), errBadRect},
		{"read from slot 0", gfxCmdCacheToSurface, le16(0, 1, 0), errGFXLimit},
		{"inverted fill", gfxCmdSolidFill, append(le16(1, 0, 0, 1), le16(50, 0, 10, 8)...), errBadRect},
	}
	for _, tt := range tests {
		if err := d.pdu(tt.cmd, tt.body); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}

	full := 0
	for slot := uint16(2); ; slot++ {
		err := d.pdu(gfxCmdSurfaceToCache, toCache(slot, [4]uint16{0, 0, 1920, 1080}))
		if errors.Is(err, errGFXLimit) {
			break
		}
		if err != nil || slot > 100 {
			t.Fatalf("slot %d: %v", slot, err)
		}
		full = int(slot)
	}
	if full*1920*1080*4 > gfxCacheBytes {
		t.Errorf("%d slots of a full screen were cached", full)
	}
	if err := d.pdu(gfxCmdEvictCache, le16(1)); err != nil {
		t.Fatal(err)
	}
	if err := d.pdu(gfxCmdSurfaceToCache, toCache(uint16(full+1), [4]uint16{0, 0, 1920, 1080})); err != nil {
		t.Errorf("an evicted slot did not free its bytes: %v", err)
	}

	if err := d.pdu(gfxCmdResetGraphics, reset(64, 64)); err != nil || len(c.cache) != 0 {
		t.Errorf("reset kept %d cache slots: %v", len(c.cache), err)
	}
}

func TestH264Pictures(t *testing.T) {
	good := image.NewYCbCr(image.Rect(0, 0, 33, 17), image.YCbCrSubsampleRatio420)
	short := image.NewYCbCr(image.Rect(0, 0, 33, 17), image.YCbCrSubsampleRatio420)
	short.Cr = short.Cr[:len(short.Cr)-1]
	moved := image.NewYCbCr(image.Rect(2, 0, 33, 17), image.YCbCrSubsampleRatio420)

	for name, tt := range map[string]struct {
		pic *image.YCbCr
		ok  bool
	}{
		"4:2:0":             {good, true},
		"4:4:4":             {image.NewYCbCr(image.Rect(0, 0, 33, 17), image.YCbCrSubsampleRatio444), false},
		"4:1:0":             {image.NewYCbCr(image.Rect(0, 0, 33, 17), image.YCbCrSubsampleRatio410), false},
		"short chroma":      {short, false},
		"not at the origin": {moved, false},
		"empty":             {image.NewYCbCr(image.Rect(0, 0, 0, 0), image.YCbCrSubsampleRatio420), false},
	} {
		d := NewGFXDecoder(NewCompositor())
		d.newH264 = func() (H264Decoder, error) { return &fakeH264{pic: tt.pic}, nil }

		_, err := d.decodeH264(1, []byte{0, 0, 0, 1})
		if (err == nil) != tt.ok {
			t.Errorf("%s: %v", name, err)
		}
	}

	var made []*fakeH264
	d := NewGFXDecoder(NewCompositor())
	d.newH264 = func() (H264Decoder, error) {
		f := &fakeH264{pic: good}
		made = append(made, f)
		return f, nil
	}
	if _, err := d.decodeH264(1, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil || !made[0].closed {
		t.Errorf("Close left the decoder open: %v", err)
	}
	if _, err := d.decodeH264(2, nil); err == nil || len(made) != 1 {
		t.Errorf("a closed decoder made a new H.264 decoder: %v", err)
	}
}
