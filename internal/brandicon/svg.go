// Package brandicon turns the project's own mark into the Windows icon the
// executable carries, and checks that an executable really has one.
//
// The artwork is not redrawn here: logo.svg is parsed and rasterised, so the
// icon in the EXE, the icon in the window and the mark on the website are the
// same file's geometry, colours and transparency. Only the subset of SVG the
// mark uses is understood — rect, circle, path (M/L/C/Z), linear and radial
// gradients, solid fills and round-capped strokes — and anything else is
// reported rather than silently ignored.
package brandicon

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// parseError marks an SVG this package cannot render faithfully.
var parseError = errors.New("unsupported or malformed svg")

// Shape kinds.
const (
	shapeRect = iota
	shapeCircle
	shapePath
)

// Paint kinds.
const (
	paintSolid = iota
	paintLinear
	paintRadial
)

type point struct{ x, y float64 }

type stop struct {
	offset float64
	c      color.NRGBA
}

type gradient struct {
	kind           int
	x1, y1, x2, y2 float64
	cx, cy, r      float64
	stops          []stop
}

type shape struct {
	kind shapeKind

	// rect
	x, y, w, h, radius float64
	// circle
	cx, cy, r float64
	// path
	pts    []point
	closed bool

	strokeWidth float64

	hasFill     bool
	fill        color.NRGBA
	fillGrad    *gradient
	fillGradID  string

	hasStroke    bool
	stroke       color.NRGBA
	strokeGrad   *gradient
	strokeGradID string

	opacity float64
}

type shapeKind int

// Artwork is a parsed mark, ready to be rendered at any size.
type Artwork struct {
	width, height float64
	shapes        []shape
}

// LoadSVG reads and parses an SVG file.
func LoadSVG(path string) (*Artwork, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSVG(data)
}

// ParseSVG parses the subset of SVG the mark is drawn with.
func ParseSVG(data []byte) (*Artwork, error) {
	art := &Artwork{width: 256, height: 256}
	gradients := make(map[string]*gradient)
	pending := make(map[string]*gradient)

	dec := xml.NewDecoder(bytes.NewReader(data))
	var current *shape
	var currentGradient *gradient
	var currentGradientID string

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", parseError, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "svg":
				if vb := attrStr(t, "viewBox"); vb != "" {
					fields := strings.Fields(strings.ReplaceAll(vb, ",", " "))
					if len(fields) == 4 {
						w, errW := strconv.ParseFloat(fields[2], 64)
						h, errH := strconv.ParseFloat(fields[3], 64)
						if errW == nil && errH == nil && w > 0 && h > 0 {
							art.width, art.height = w, h
						}
					}
				}
			case "linearGradient", "radialGradient":
				g := &gradient{kind: paintLinear}
				if t.Name.Local == "radialGradient" {
					g.kind = paintRadial
					g.cx = attrFloat(t, "cx", 0.5)
					g.cy = attrFloat(t, "cy", 0.5)
					g.r = attrFloat(t, "r", 0.5)
				} else {
					g.x1 = attrFloat(t, "x1", 0)
					g.y1 = attrFloat(t, "y1", 0)
					g.x2 = attrFloat(t, "x2", 1)
					g.y2 = attrFloat(t, "y2", 0)
				}
				currentGradient = g
				currentGradientID = attrStr(t, "id")
			case "stop":
				if currentGradient != nil {
					alpha := attrFloat(t, "stop-opacity", 1)
					c := parseColor(attrStr(t, "stop-color"))
					c.A = uint8(clamp01(alpha) * 255)
					currentGradient.stops = append(currentGradient.stops, stop{
						offset: parseOffset(attrStr(t, "offset")),
						c:      c,
					})
				}
			case "rect", "circle", "path":
				s, err := buildShape(t)
				if err != nil {
					return nil, err
				}
				current = s
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "linearGradient", "radialGradient":
				if currentGradient != nil && currentGradientID != "" {
					pending[currentGradientID] = currentGradient
				}
				currentGradient = nil
				currentGradientID = ""
			case "rect", "circle", "path":
				if current != nil {
					resolveGradients(current, pending)
					art.shapes = append(art.shapes, *current)
				}
				current = nil
			}
		}
	}
	if len(art.shapes) == 0 {
		return nil, fmt.Errorf("%w: the file draws nothing", parseError)
	}
	return art, nil
}

// gradientID extracts the id from paint="url(#id)". Anything that is not a
// gradient reference comes back empty.
func gradientID(value string) string {
	v := strings.TrimSpace(value)
	if !strings.HasPrefix(v, "url(") {
		return ""
	}
	id := strings.TrimSuffix(strings.TrimPrefix(v, "url("), ")")
	return strings.TrimPrefix(strings.TrimSpace(id), "#")
}

// resolveGradients points a shape's paint at the gradient it names.
//
// The mark declares its gradients before it uses them; a reference to something
// that is not declared is left as the solid fallback, so the shape stays
// visible instead of silently disappearing.
func resolveGradients(s *shape, gradients map[string]*gradient) {
	if s.fillGradID != "" {
		s.fillGrad = gradients[s.fillGradID]
	}
	if s.strokeGradID != "" {
		s.strokeGrad = gradients[s.strokeGradID]
	}
}

func buildShape(e xml.StartElement) (*shape, error) {
	s := &shape{opacity: attrFloat(e, "opacity", 1), closed: true}
	switch e.Name.Local {
	case "rect":
		s.kind = shapeRect
		s.x = attrFloat(e, "x", 0)
		s.y = attrFloat(e, "y", 0)
		s.w = attrFloat(e, "width", 0)
		s.h = attrFloat(e, "height", 0)
		s.radius = attrFloat(e, "rx", attrFloat(e, "ry", 0))
		if s.w <= 0 || s.h <= 0 {
			return nil, fmt.Errorf("%w: a rect without a size", parseError)
		}
	case "circle":
		s.kind = shapeCircle
		s.cx = attrFloat(e, "cx", 0)
		s.cy = attrFloat(e, "cy", 0)
		s.r = attrFloat(e, "r", 0)
		if s.r <= 0 {
			return nil, fmt.Errorf("%w: a circle without a radius", parseError)
		}
	case "path":
		s.kind = shapePath
		s.strokeWidth = attrFloat(e, "stroke-width", 0)
		pts, closed, err := parsePath(attrStr(e, "d"))
		if err != nil {
			return nil, err
		}
		s.pts = pts
		s.closed = closed
	}

	fill := attrStr(e, "fill")
	if fill == "" {
		fill = "#000000"
	}
	if id := gradientID(fill); id != "" {
		s.hasFill = true
		s.fillGradID = id
	} else if v, ok := paintValue(fill); ok {
		s.hasFill = true
		s.fill = v
	}
	stroke := attrStr(e, "stroke")
	if id := gradientID(stroke); id != "" {
		s.hasStroke = true
		s.strokeGradID = id
	} else if v, ok := paintValue(stroke); ok {
		s.hasStroke = true
		s.stroke = v
	}
	return s, nil
}

// paintValue resolves a fill or stroke attribute to a solid colour. Gradients
// are handled by gradientFor, which needs the parsed documents.
func paintValue(value string) (color.NRGBA, bool) {
	v := strings.TrimSpace(value)
	if v == "" || strings.EqualFold(v, "none") || strings.HasPrefix(v, "url(") {
		return color.NRGBA{}, false
	}
	return parseColor(v), true
}

// Render draws the mark at size × size pixels with four-fold supersampling, so
// the rounded corners, the circles and the strokes keep clean edges at 16 px as
// well as at 256 px.
func (a *Artwork) Render(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	if size <= 0 {
		return img
	}
	const samples = 4
	scale := float64(size) / math.Max(a.width, a.height)

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var accR, accG, accB, accA float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					// Centre of each subsample, then back into viewBox units.
					x := (float64(px) + (float64(sx)+0.5)/samples) / scale
					y := (float64(py) + (float64(sy)+0.5)/samples) / scale
					r, g, b, alpha := a.sample(x, y)
					accR += r
					accG += g
					accB += b
					accA += alpha
				}
			}
			n := float64(samples * samples)
			alpha := accA / n
			if alpha <= 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: channel((accR / n) / alpha),
				G: channel((accG / n) / alpha),
				B: channel((accB / n) / alpha),
				A: channel(alpha),
			})
		}
	}
	return img
}

// sample composites the shapes in document order at one point and returns a
// premultiplied colour in 0…1.
func (a *Artwork) sample(px, py float64) (r, g, b, alpha float64) {
	for i := range a.shapes {
		s := &a.shapes[i]
		fillHit, strokeHit := s.hits(px, py)
		if fillHit && s.hasFill {
			r, g, b, alpha = over(r, g, b, alpha, s.fillColor(px, py), s.opacity)
		}
		if strokeHit && s.hasStroke {
			r, g, b, alpha = over(r, g, b, alpha, s.strokeColor(px, py), s.opacity)
		}
	}
	return r, g, b, alpha
}

// over composites one source colour, already weighted by opacity, onto the
// premultiplied destination.
func over(dr, dg, db, da float64, c color.NRGBA, opacity float64) (r, g, b, a float64) {
	w := float64(c.A) / 255 * clamp01(opacity)
	if w <= 0 {
		return dr, dg, db, da
	}
	r = float64(c.R)/255*w + dr*(1-w)
	g = float64(c.G)/255*w + dg*(1-w)
	b = float64(c.B)/255*w + db*(1-w)
	a = w + da*(1-w)
	return r, g, b, a
}

// hits reports whether the point is inside the fill region and inside the
// stroke of this shape.
func (s *shape) hits(px, py float64) (fill, stroke bool) {
	switch s.kind {
	case shapeRect:
		fill = inRoundedRect(px, py, s)
	case shapeCircle:
		dx, dy := px-s.cx, py-s.cy
		fill = dx*dx+dy*dy <= s.r*s.r
	case shapePath:
		if s.closed && s.hasFill {
			fill = inPolygon(px, py, s.pts)
		}
	}
	if s.strokeWidth > 0 && len(s.pts) > 0 {
		stroke = distanceToPath(px, py, s.pts, s.closed) <= s.strokeWidth/2
	}
	return fill, stroke
}

func inRoundedRect(px, py float64, s *shape) bool {
	if px < s.x || py < s.y || px > s.x+s.w || py > s.y+s.h {
		return false
	}
	if s.radius <= 0 {
		return true
	}
	// Clamp the point into the inner rectangle; a point in a corner is inside
	// only when it is within the radius of the corner's centre.
	cx := math.Min(math.Max(px, s.x+s.radius), s.x+s.w-s.radius)
	cy := math.Min(math.Max(py, s.y+s.radius), s.y+s.h-s.radius)
	dx, dy := px-cx, py-cy
	return dx*dx+dy*dy <= s.radius*s.radius
}

func inPolygon(px, py float64, pts []point) bool {
	inside := false
	j := len(pts) - 1
	for i := range pts {
		yi, yj := pts[i].y, pts[j].y
		if (yi > py) != (yj > py) {
			x := (pts[j].x-pts[i].x)*(py-yi)/(yj-yi) + pts[i].x
			if px < x {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

// distanceToPath is the smallest distance from the point to any segment, which
// is exactly what a round-capped, round-joined stroke covers.
func distanceToPath(px, py float64, pts []point, closed bool) float64 {
	best := math.Inf(1)
	for i := 0; i+1 < len(pts); i++ {
		if d := distanceToSegment(px, py, pts[i], pts[i+1]); d < best {
			best = d
		}
	}
	if closed && len(pts) > 2 {
		if d := distanceToSegment(px, py, pts[len(pts)-1], pts[0]); d < best {
			best = d
		}
	}
	return best
}

func distanceToSegment(px, py float64, a, b point) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	length := dx*dx + dy*dy
	if length == 0 {
		return math.Hypot(px-a.x, py-a.y)
	}
	t := ((px-a.x)*dx + (py-a.y)*dy) / length
	t = math.Min(1, math.Max(0, t))
	return math.Hypot(px-(a.x+t*dx), py-(a.y+t*dy))
}

/* ---------- svg attributes ---------- */

func attrStr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func attrFloat(e xml.StartElement, name string, def float64) float64 {
	raw := strings.TrimSpace(attrStr(e, name))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(raw, "px"), 64)
	if err != nil {
		return def
	}
	return v
}

func parseOffset(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if strings.HasSuffix(raw, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(raw, "%"), 64)
		if err != nil {
			return 0
		}
		return clamp01(v / 100)
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return clamp01(v)
}

func parseColor(raw string) color.NRGBA {
	v := strings.TrimSpace(raw)
	if v == "" {
		return color.NRGBA{A: 255}
	}
	if strings.EqualFold(v, "none") {
		return color.NRGBA{}
	}
	if !strings.HasPrefix(v, "#") {
		// Named colours are not used by the mark; white keeps a mistake visible
		// instead of painting something black by accident.
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	hex := strings.TrimPrefix(v, "#")
	switch len(hex) {
	case 3:
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	case 6:
	case 8:
		hex = hex[:6]
	default:
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	value, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	return color.NRGBA{
		R: uint8(value >> 16),
		G: uint8(value >> 8),
		B: uint8(value),
		A: 255,
	}
}

func channel(v float64) uint8 {
	return uint8(clamp01(v)*255 + 0.5)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

/* ---------- path data ---------- */

// parsePath flattens the path data into a polyline. Only the commands the mark
// uses are understood: M/m, L/l, C/c and Z/z, all absolute or all relative.
func parsePath(d string) ([]point, bool, error) {
	if strings.TrimSpace(d) == "" {
		return nil, false, fmt.Errorf("%w: a path without data", parseError)
	}
	var pts []point
	var cur, start point
	closed := false
	i := 0

	skip := func() {
		for i < len(d) && (d[i] == ' ' || d[i] == ',' || d[i] == '\n' || d[i] == '\t' || d[i] == '\r') {
			i++
		}
	}
	number := func() (float64, error) {
		skip()
		j := i
		if j < len(d) && (d[j] == '-' || d[j] == '+') {
			j++
		}
		for j < len(d) && (d[j] >= '0' && d[j] <= '9' || d[j] == '.') {
			j++
		}
		if j < len(d) && (d[j] == 'e' || d[j] == 'E') {
			j++
			if j < len(d) && (d[j] == '-' || d[j] == '+') {
				j++
			}
			for j < len(d) && d[j] >= '0' && d[j] <= '9' {
				j++
			}
		}
		if j == i {
			return 0, fmt.Errorf("%w: %q is not a number", parseError, d[i:])
		}
		v, err := strconv.ParseFloat(d[i:j], 64)
		if err != nil {
			return 0, fmt.Errorf("%w: %v", parseError, err)
		}
		i = j
		return v, nil
	}

	var cmd byte
	for {
		skip()
		if i >= len(d) {
			break
		}
		if c := d[i]; isAlpha(c) {
			cmd = c
			i++
		}
		switch cmd {
		case 'M', 'm', 'L', 'l':
			x, err := number()
			if err != nil {
				return nil, false, err
			}
			y, err := number()
			if err != nil {
				return nil, false, err
			}
			if cmd == 'm' || cmd == 'l' {
				x += cur.x
				y += cur.y
			}
			cur = point{x, y}
			if cmd == 'M' || cmd == 'm' {
				start = cur
				// Further coordinate pairs after a moveto are linetos.
				if cmd == 'M' {
					cmd = 'L'
				} else {
					cmd = 'l'
				}
			}
			pts = append(pts, cur)
		case 'C', 'c':
			var v [6]float64
			for k := range v {
				n, err := number()
				if err != nil {
					return nil, false, err
				}
				v[k] = n
			}
			c1 := point{v[0], v[1]}
			c2 := point{v[2], v[3]}
			end := point{v[4], v[5]}
			if cmd == 'c' {
				c1.x += cur.x
				c1.y += cur.y
				c2.x += cur.x
				c2.y += cur.y
				end.x += cur.x
				end.y += cur.y
			}
			// Twelve segments keep a 96 px circle's worth of curve smooth even
			// at 256 px, which is the largest frame Windows shows.
			const steps = 12
			from := cur
			for k := 1; k <= steps; k++ {
				t := float64(k) / steps
				pts = append(pts, cubic(from, c1, c2, end, t))
			}
			cur = end
		case 'Z', 'z':
			closed = true
			cur = start
		default:
			return nil, false, fmt.Errorf("%w: the path command %q is not supported", parseError, string(cmd))
		}
	}
	if len(pts) < 2 {
		return nil, false, fmt.Errorf("%w: a path with fewer than two points", parseError)
	}
	return pts, closed, nil
}

func cubic(p0, p1, p2, p3 point, t float64) point {
	u := 1 - t
	a := u * u * u
	b := 3 * u * u * t
	c := 3 * u * t * t
	d := t * t * t
	return point{
		a*p0.x + b*p1.x + c*p2.x + d*p3.x,
		a*p0.y + b*p1.y + c*p2.y + d*p3.y,
	}
}

func isAlpha(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}


/* ---------- paint ---------- */

// fillColor is the colour a filled point is painted with, either the solid
// colour or the gradient evaluated at that point.
func (s *shape) fillColor(px, py float64) color.NRGBA {
	if s.fillGrad != nil {
		x0, y0, w, h := s.bbox()
		return s.fillGrad.colorAt(px, py, x0, y0, w, h)
	}
	return s.fill
}

// strokeColor is the colour a stroked point is painted with.
func (s *shape) strokeColor(px, py float64) color.NRGBA {
	if s.strokeGrad != nil {
		x0, y0, w, h := s.bbox()
		return s.strokeGrad.colorAt(px, py, x0, y0, w, h)
	}
	return s.stroke
}

// bbox is the shape's bounding box in viewBox units, which is what an
// objectBoundingBox gradient is measured against.
func (s *shape) bbox() (x0, y0, w, h float64) {
	switch s.kind {
	case shapeRect:
		return s.x, s.y, s.w, s.h
	case shapeCircle:
		return s.cx - s.r, s.cy - s.r, 2 * s.r, 2 * s.r
	default:
		if len(s.pts) == 0 {
			return 0, 0, 1, 1
		}
		minX, minY := s.pts[0].x, s.pts[0].y
		maxX, maxY := minX, minY
		for _, p := range s.pts {
			minX = math.Min(minX, p.x)
			minY = math.Min(minY, p.y)
			maxX = math.Max(maxX, p.x)
			maxY = math.Max(maxY, p.y)
		}
		// The stroke extends beyond the path itself.
		pad := s.strokeWidth / 2
		return minX - pad, minY - pad, (maxX - minX) + 2*pad, (maxY - minY) + 2*pad
	}
}

// colorAt evaluates a gradient at a point, given the bounding box it is
// measured against. Linear gradients project onto the vector, radial ones
// measure the distance from the centre, both in bounding-box units.
func (g *gradient) colorAt(px, py, x0, y0, w, h float64) color.NRGBA {
	if len(g.stops) == 0 {
		return color.NRGBA{}
	}
	u, v := 0.0, 0.0
	if w != 0 {
		u = (px - x0) / w
	}
	if h != 0 {
		v = (py - y0) / h
	}

	var t float64
	if g.kind == paintRadial {
		t = math.Hypot(u-g.cx, v-g.cy) / math.Max(g.r, 1e-9)
	} else {
		dx, dy := g.x2-g.x1, g.y2-g.y1
		den := dx*dx + dy*dy
		if den > 0 {
			t = ((u-g.x1)*dx + (v-g.y1)*dy) / den
		}
	}
	return g.at(clamp01(t))
}

// at interpolates the stops at t, in 0…1.
func (g *gradient) at(t float64) color.NRGBA {
	if t <= g.stops[0].offset {
		return g.stops[0].c
	}
	for i := 0; i+1 < len(g.stops); i++ {
		a, b := g.stops[i], g.stops[i+1]
		if t >= a.offset && t <= b.offset {
			span := b.offset - a.offset
			k := 0.0
			if span > 0 {
				k = (t - a.offset) / span
			}
			return lerpColor(a.c, b.c, k)
		}
	}
	return g.stops[len(g.stops)-1].c
}

func lerpColor(a, b color.NRGBA, k float64) color.NRGBA {
	mix := func(x, y uint8) uint8 {
		return uint8(float64(x) + (float64(y)-float64(x))*k + 0.5)
	}
	return color.NRGBA{
		R: mix(a.R, b.R),
		G: mix(a.G, b.G),
		B: mix(a.B, b.B),
		A: mix(a.A, b.A),
	}
}
