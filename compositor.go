package rdp

import (
	"image"
)

type surface struct {
	pix    []byte
	bounds image.Rectangle
	mapped bool
	at     image.Point
	dirty  image.Rectangle
}

type tile struct {
	pix  []byte
	size image.Point
}

// Compositor is a GFXHandler that keeps the surfaces and caches of the graphics pipeline and draws the mapped surfaces into one RGBA picture.
type Compositor struct {
	// OnFrame is called after each frame with the part of the picture that changed.
	OnFrame func(dirty image.Rectangle)

	pix      []byte
	size     image.Point
	surfaces map[uint16]*surface
	cache    map[uint16]*tile
	glyphs   map[uint16]*tile
}

// NewCompositor returns an empty compositor.
func NewCompositor() *Compositor {
	return &Compositor{surfaces: map[uint16]*surface{}, cache: map[uint16]*tile{}, glyphs: map[uint16]*tile{}}
}

// Picture returns the composed picture, 4 bytes per pixel in the order R, G, B, A, and its size.
func (c *Compositor) Picture() ([]byte, int, int) {
	return c.pix, c.size.X, c.size.Y
}

// ResetGraphics implements GFXHandler.
func (c *Compositor) ResetGraphics(width, height int) {
	width, height = max(width, 0), max(height, 0)
	c.size = image.Pt(width, height)
	c.pix = make([]byte, width*height*4)
	clear(c.surfaces)
	clear(c.cache)
}

// CreateSurface implements GFXHandler.
func (c *Compositor) CreateSurface(id uint16, width, height int) {
	width, height = max(width, 0), max(height, 0)
	c.surfaces[id] = &surface{pix: make([]byte, width*height*4), bounds: image.Rect(0, 0, width, height)}
}

// DeleteSurface implements GFXHandler.
func (c *Compositor) DeleteSurface(id uint16) {
	delete(c.surfaces, id)
}

// MapSurfaceToOutput implements GFXHandler.
func (c *Compositor) MapSurfaceToOutput(id uint16, x, y int) {
	if s := c.surfaces[id]; s != nil {
		s.mapped, s.at, s.dirty = true, image.Pt(x, y), s.bounds
	}
}

// StartFrame implements GFXHandler.
func (c *Compositor) StartFrame(uint32) {}

// EndFrame implements GFXHandler.
func (c *Compositor) EndFrame(uint32) {
	var changed image.Rectangle

	out := image.Rect(0, 0, c.size.X, c.size.Y)

	for _, s := range c.surfaces {
		if !s.mapped || s.dirty.Empty() {
			continue
		}

		area := s.dirty.Add(s.at).Intersect(out)
		s.dirty = image.Rectangle{}

		if area.Empty() {
			continue
		}

		for y := area.Min.Y; y < area.Max.Y; y++ {
			from := s.offset(area.Min.X-s.at.X, y-s.at.Y)
			copy(c.pix[(y*c.size.X+area.Min.X)*4:(y*c.size.X+area.Max.X)*4], s.pix[from:from+area.Dx()*4])
		}

		changed = changed.Union(area)
	}

	if !changed.Empty() && c.OnFrame != nil {
		c.OnFrame(changed)
	}
}

func (s *surface) offset(x, y int) int {
	return (y*s.bounds.Dx() + x) * 4
}

func (s *surface) touch(r image.Rectangle) {
	s.dirty = s.dirty.Union(r)
}

// SolidFill implements GFXHandler.
func (c *Compositor) SolidFill(id uint16, rgba [4]byte, rects []image.Rectangle) {
	s := c.surfaces[id]
	if s == nil {
		return
	}

	for _, r := range rects {
		r = r.Intersect(s.bounds)

		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := s.pix[s.offset(r.Min.X, y):s.offset(r.Max.X, y)]
			for i := 0; i < len(row); i += 4 {
				copy(row[i:i+4], rgba[:])
			}
		}

		s.touch(r)
	}
}

func (s *surface) cut(r image.Rectangle) *tile {
	r = r.Intersect(s.bounds)
	t := &tile{pix: make([]byte, r.Dx()*r.Dy()*4), size: r.Size()}

	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(t.pix[(y-r.Min.Y)*r.Dx()*4:], s.pix[s.offset(r.Min.X, y):s.offset(r.Max.X, y)])
	}

	return t
}

func (s *surface) paste(t *tile, at image.Point) {
	r := image.Rectangle{Min: at, Max: at.Add(t.size)}.Intersect(s.bounds)

	for y := r.Min.Y; y < r.Max.Y; y++ {
		from := ((y-at.Y)*t.size.X + r.Min.X - at.X) * 4
		copy(s.pix[s.offset(r.Min.X, y):s.offset(r.Max.X, y)], t.pix[from:])
	}

	s.touch(r)
}

// SurfaceToSurface implements GFXHandler.
func (c *Compositor) SurfaceToSurface(src, dst uint16, rect image.Rectangle, points []image.Point) {
	from, to := c.surfaces[src], c.surfaces[dst]
	if from == nil || to == nil {
		return
	}

	t := from.cut(rect)

	for _, p := range points {
		to.paste(t, p)
	}
}

// SurfaceToCache implements GFXHandler.
func (c *Compositor) SurfaceToCache(id uint16, rect image.Rectangle, slot uint16) {
	if s := c.surfaces[id]; s != nil {
		c.cache[slot] = s.cut(rect)
	}
}

// CacheToSurface implements GFXHandler.
func (c *Compositor) CacheToSurface(slot uint16, id uint16, points []image.Point) {
	t, s := c.cache[slot], c.surfaces[id]
	if t == nil || s == nil {
		return
	}

	for _, p := range points {
		s.paste(t, p)
	}
}

// EvictCache implements GFXHandler.
func (c *Compositor) EvictCache(slot uint16) {
	delete(c.cache, slot)
}

// Bitmap implements GFXHandler.
func (c *Compositor) Bitmap(id uint16, rect image.Rectangle, rgba []byte) {
	s := c.surfaces[id]
	if s == nil || len(rgba) < rect.Dx()*rect.Dy()*4 {
		return
	}

	r := rect.Intersect(s.bounds)

	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := rgba[((y-rect.Min.Y)*rect.Dx()+r.Min.X-rect.Min.X)*4:]
		dst := s.pix[s.offset(r.Min.X, y):s.offset(r.Max.X, y)]

		for i := 0; i < len(dst); {
			switch src[i+3] {
			case 0xFF:
				j := i + 4
				for j < len(dst) && src[j+3] == 0xFF {
					j += 4
				}

				copy(dst[i:j], src[i:j])
				i = j
			case 0:
				i += 4
			default:
				dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i], src[i+1], src[i+2], 0xFF
				i += 4
			}
		}
	}

	s.touch(r)
}

// StoreGlyph implements GFXHandler.
func (c *Compositor) StoreGlyph(index uint16, id uint16, rect image.Rectangle) {
	if s := c.surfaces[id]; s != nil {
		c.glyphs[index] = s.cut(rect)
	}
}

// DrawGlyph implements GFXHandler.
func (c *Compositor) DrawGlyph(index uint16, id uint16, rect image.Rectangle) {
	g, s := c.glyphs[index], c.surfaces[id]
	if g == nil || s == nil || rect.Dx() <= 0 {
		return
	}

	run := &tile{pix: g.pix[:min(len(g.pix), rect.Dx()*rect.Dy()*4)], size: image.Pt(rect.Dx(), 0)}
	run.size.Y = len(run.pix) / (rect.Dx() * 4)
	run.pix = run.pix[:run.size.X*run.size.Y*4]

	s.paste(run, rect.Min)
}
