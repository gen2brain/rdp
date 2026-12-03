package rdp

import (
	"bytes"
	"encoding/binary"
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

	want := []byte{clamp8(100 + (403*100)>>8), clamp8(100 - (120*100)>>8), 100, 255}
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
