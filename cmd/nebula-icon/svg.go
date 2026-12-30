package main

// SVG input for the icon tool.
//
// The mark is a small, flat SVG: paths, solid paints, linear gradients and
// strokes. The rasteriser below implements exactly that subset — the same one
// Nebula-Launcher's tools/nebula-icon reads — so the icon is generated from the
// source logo.svg, with no external SVG library and no committed raster copy to
// fall out of step.

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

type svgPoint struct {
	x float64
	y float64
}

type svgColour struct {
	r, g, b, a float64
}

type svgStop struct {
	offset float64
	colour svgColour
}

type svgGradient struct {
	id             string
	x1, y1, x2, y2 float64
	stops          []svgStop
}

type svgPaint struct {
	none       bool
	gradient   bool
	gradientID string
	colour     svgColour
}

type svgShape struct {
	subpaths      [][]svgPoint
	fill          svgPaint
	stroke        svgPaint
	fillOpacity   float64
	strokeOpaque  float64
	opacity       float64
	strokeWidth   float64
	minX, minY    float64
	maxX, maxY    float64
}

const (
	svgCanvas  = 256
	svgSamples = 4
)

func svgTrim(text string) string {
	return strings.Trim(text, " \t\r\n")
}

// svgAttribute reads name="value" out of one opening tag.
func svgAttribute(tag, name string) string {
	needle := " " + name + "=\""
	at := strings.Index(tag, needle)
	if at < 0 {
		if !strings.HasPrefix(tag, name+"=\"") {
			return ""
		}
		value := len(name) + 2
		close := strings.IndexByte(tag[value:], '"')
		if close < 0 {
			return ""
		}
		return tag[value : value+close]
	}
	value := at + len(needle)
	close := strings.IndexByte(tag[value:], '"')
	if close < 0 {
		return ""
	}
	return tag[value : value+close]
}

func svgNumber(text string, fallback float64) float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil {
		return fallback
	}
	return value
}

func svgHex(text string) (int, bool) {
	value, err := strconv.ParseUint(text, 16, 32)
	if err != nil {
		return 0, false
	}
	return int(value), true
}

func svgParseColour(text string, fallback svgColour) svgColour {
	value := svgTrim(text)
	if len(value) < 2 || value[0] != '#' {
		return fallback
	}
	value = value[1:]
	if len(value) == 3 {
		value = string([]byte{value[0], value[0], value[1], value[1], value[2], value[2]})
	}
	if len(value) != 6 {
		return fallback
	}
	r, okR := svgHex(value[0:2])
	g, okG := svgHex(value[2:4])
	b, okB := svgHex(value[4:6])
	if !okR || !okG || !okB {
		return fallback
	}
	return svgColour{
		r: float64(r) / 255.0,
		g: float64(g) / 255.0,
		b: float64(b) / 255.0,
		a: 1.0,
	}
}

func svgParsePaint(text string, defaultBlack bool) svgPaint {
	var paint svgPaint
	value := svgTrim(text)
	if value == "none" {
		paint.none = true
		return paint
	}
	if strings.HasPrefix(value, "url(#") && len(value) > 6 {
		paint.gradient = true
		close := strings.IndexByte(value[5:], ')')
		if close < 0 {
			paint.gradientID = value[5:]
		} else {
			paint.gradientID = value[5 : 5+close]
		}
		return paint
	}
	if value == "" {
		if !defaultBlack {
			paint.none = true
			return paint
		}
		paint.colour = svgColour{0, 0, 0, 1}
		return paint
	}
	paint.colour = svgParseColour(value, svgColour{0, 0, 0, 1})
	return paint
}

func svgGradientColour(gradient svgGradient, t float64) svgColour {
	if len(gradient.stops) == 0 {
		return svgColour{0, 0, 0, 1}
	}
	if t <= gradient.stops[0].offset {
		return gradient.stops[0].colour
	}
	last := gradient.stops[len(gradient.stops)-1]
	if t >= last.offset {
		return last.colour
	}
	for i := 1; i < len(gradient.stops); i++ {
		right := gradient.stops[i]
		if t > right.offset {
			continue
		}
		left := gradient.stops[i-1]
		span := right.offset - left.offset
		k := 0.0
		if span > 0 {
			k = (t - left.offset) / span
		}
		return svgColour{
			r: left.colour.r + (right.colour.r-left.colour.r)*k,
			g: left.colour.g + (right.colour.g-left.colour.g)*k,
			b: left.colour.b + (right.colour.b-left.colour.b)*k,
			a: left.colour.a + (right.colour.a-left.colour.a)*k,
		}
	}
	return last.colour
}

func svgPaintColour(paint svgPaint, x, y float64, shape svgShape, gradients []svgGradient, opacity float64) (svgColour, bool) {
	if paint.none {
		return svgColour{}, false
	}
	if !paint.gradient {
		out := paint.colour
		out.a *= opacity
		return out, true
	}
	for _, gradient := range gradients {
		if gradient.id != paint.gradientID {
			continue
		}
		width := math.Max(1e-9, shape.maxX-shape.minX)
		height := math.Max(1e-9, shape.maxY-shape.minY)
		u := (x - shape.minX) / width
		v := (y - shape.minY) / height
		dx := gradient.x2 - gradient.x1
		dy := gradient.y2 - gradient.y1
		length2 := dx*dx + dy*dy
		t := 0.0
		if length2 > 1e-12 {
			t = ((u-gradient.x1)*dx + (v-gradient.y1)*dy) / length2
		}
		t = math.Max(0, math.Min(1, t))
		out := svgGradientColour(gradient, t)
		out.a *= opacity
		return out, true
	}
	return svgColour{}, false
}

// svgPathReader reads the numbers and letters of a path's d attribute.
type svgPathReader struct {
	data string
	pos  int
}

func (r *svgPathReader) skipSeparators() {
	for r.pos < len(r.data) && strings.IndexByte(" \t\r\n,", r.data[r.pos]) >= 0 {
		r.pos++
	}
}

func (r *svgPathReader) readNumber() (float64, bool) {
	r.skipSeparators()
	if r.pos >= len(r.data) {
		return 0, false
	}
	first := r.data[r.pos]
	if !(first == '-' || first == '+' || first == '.' || (first >= '0' && first <= '9')) {
		return 0, false
	}
	start := r.pos
	if r.data[r.pos] == '-' || r.data[r.pos] == '+' {
		r.pos++
	}
	for r.pos < len(r.data) && ((r.data[r.pos] >= '0' && r.data[r.pos] <= '9') || r.data[r.pos] == '.') {
		r.pos++
	}
	if r.pos < len(r.data) && (r.data[r.pos] == 'e' || r.data[r.pos] == 'E') {
		r.pos++
		if r.pos < len(r.data) && (r.data[r.pos] == '-' || r.data[r.pos] == '+') {
			r.pos++
		}
		for r.pos < len(r.data) && r.data[r.pos] >= '0' && r.data[r.pos] <= '9' {
			r.pos++
		}
	}
	value, err := strconv.ParseFloat(r.data[start:r.pos], 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

func (r *svgPathReader) atEnd() bool {
	r.skipSeparators()
	return r.pos >= len(r.data)
}

func (r *svgPathReader) command() byte {
	r.skipSeparators()
	if r.pos >= len(r.data) {
		return 0
	}
	c := r.data[r.pos]
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
		r.pos++
		return c
	}
	return 0
}

func svgCubicPoint(p0, p1, p2, p3 svgPoint, t float64) svgPoint {
	u := 1 - t
	b0 := u * u * u
	b1 := 3 * u * u * t
	b2 := 3 * u * t * t
	b3 := t * t * t
	return svgPoint{
		x: b0*p0.x + b1*p1.x + b2*p2.x + b3*p3.x,
		y: b0*p0.y + b1*p1.y + b2*p2.y + b3*p3.y,
	}
}

func svgAppendCubic(out []svgPoint, p0, p1, p2, p3 svgPoint) []svgPoint {
	const segments = 16
	for i := 1; i <= segments; i++ {
		out = append(out, svgCubicPoint(p0, p1, p2, p3, float64(i)/segments))
	}
	return out
}

func svgParsePathData(data string) ([][]svgPoint, bool) {
	reader := svgPathReader{data: data}
	var subpaths [][]svgPoint
	var currentPath []svgPoint
	current := svgPoint{}
	start := svgPoint{}
	previousCubicControl := svgPoint{}
	hadCubic := false
	var command byte

	flush := func() {
		if len(currentPath) > 0 {
			subpaths = append(subpaths, currentPath)
			currentPath = nil
		}
	}

	for !reader.atEnd() {
		next := reader.command()
		if next != 0 {
			command = next
		}
		if command == 0 {
			break
		}
		switch command {
		case 'Z', 'z':
			current = start
			flush()
			command = 0
		case 'M', 'm':
			x, okX := reader.readNumber()
			y, okY := reader.readNumber()
			if !okX || !okY {
				return nil, false
			}
			flush()
			if command == 'm' {
				x += current.x
				y += current.y
			}
			current = svgPoint{x: x, y: y}
			start = current
			currentPath = append(currentPath, current)
			if command == 'M' {
				command = 'L'
			} else {
				command = 'l'
			}
			hadCubic = false
		case 'L', 'l':
			x, okX := reader.readNumber()
			y, okY := reader.readNumber()
			if !okX || !okY {
				return nil, false
			}
			if command == 'l' {
				x += current.x
				y += current.y
			}
			current = svgPoint{x: x, y: y}
			currentPath = append(currentPath, current)
			hadCubic = false
		case 'H', 'h':
			x, ok := reader.readNumber()
			if !ok {
				return nil, false
			}
			if command == 'h' {
				current.x += x
			} else {
				current.x = x
			}
			currentPath = append(currentPath, current)
			hadCubic = false
		case 'V', 'v':
			y, ok := reader.readNumber()
			if !ok {
				return nil, false
			}
			if command == 'v' {
				current.y += y
			} else {
				current.y = y
			}
			currentPath = append(currentPath, current)
			hadCubic = false
		case 'C', 'c', 'S', 's':
			c1 := current
			var c2, end svgPoint
			smooth := command == 'S' || command == 's'
			relative := command == 'c' || command == 's'
			if !smooth {
				var okX, okY bool
				c1.x, okX = reader.readNumber()
				c1.y, okY = reader.readNumber()
				if !okX || !okY {
					return nil, false
				}
			}
			var ok1, ok2, ok3, ok4 bool
			c2.x, ok1 = reader.readNumber()
			c2.y, ok2 = reader.readNumber()
			end.x, ok3 = reader.readNumber()
			end.y, ok4 = reader.readNumber()
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return nil, false
			}
			if relative {
				if !smooth {
					c1.x += current.x
					c1.y += current.y
				}
				c2.x += current.x
				c2.y += current.y
				end.x += current.x
				end.y += current.y
			}
			if smooth {
				if hadCubic {
					c1 = svgPoint{x: 2*current.x - previousCubicControl.x, y: 2*current.y - previousCubicControl.y}
				} else {
					c1 = current
				}
			}
			currentPath = svgAppendCubic(currentPath, current, c1, c2, end)
			previousCubicControl = c2
			hadCubic = true
			current = end
		default:
			// An unsupported command: stop at the first bytes this rasteriser
			// cannot read.
			return nil, false
		}
	}
	flush()
	return subpaths, len(subpaths) > 0
}

func svgPointInPolygon(polygon []svgPoint, x, y float64) bool {
	inside := false
	j := len(polygon) - 1
	for i := 0; i < len(polygon); i++ {
		a := polygon[i]
		b := polygon[j]
		if (a.y > y) != (b.y > y) && x < (b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x {
			inside = !inside
		}
		j = i
	}
	return inside
}

func svgDistanceToSegment(px, py float64, a, b svgPoint) float64 {
	dx := b.x - a.x
	dy := b.y - a.y
	length2 := dx*dx + dy*dy
	t := 0.0
	if length2 > 1e-12 {
		t = ((px-a.x)*dx + (py-a.y)*dy) / length2
	}
	t = math.Max(0, math.Min(1, t))
	cx := a.x + dx*t
	cy := a.y + dy*t
	ex := px - cx
	ey := py - cy
	return math.Sqrt(ex*ex + ey*ey)
}

func svgComposite(destination *svgColour, source svgColour) {
	if source.a <= 0 {
		return
	}
	outAlpha := source.a + destination.a*(1-source.a)
	if outAlpha <= 1e-12 {
		return
	}
	destination.r = (source.r*source.a + destination.r*destination.a*(1-source.a)) / outAlpha
	destination.g = (source.g*source.a + destination.g*destination.a*(1-source.a)) / outAlpha
	destination.b = (source.b*source.a + destination.b*destination.a*(1-source.a)) / outAlpha
	destination.a = outAlpha
}

func svgParse(text string) (viewX, viewY, viewWidth, viewHeight float64, gradients []svgGradient, shapes []svgShape, err error) {
	svgTag := strings.Index(text, "<svg")
	if svgTag < 0 {
		return 0, 0, 0, 0, nil, nil, errors.New("the file carries no <svg> tag")
	}
	svgEnd := strings.IndexByte(text[svgTag:], '>')
	if svgEnd < 0 {
		return 0, 0, 0, 0, nil, nil, errors.New("the <svg> tag is not closed")
	}
	svgHead := text[svgTag : svgTag+svgEnd]
	viewBox := svgAttribute(svgHead, "viewBox")
	if viewBox != "" {
		box := svgPathReader{data: viewBox}
		var ok [4]bool
		viewX, ok[0] = box.readNumber()
		viewY, ok[1] = box.readNumber()
		viewWidth, ok[2] = box.readNumber()
		viewHeight, ok[3] = box.readNumber()
		if !ok[0] || !ok[1] || !ok[2] || !ok[3] {
			return 0, 0, 0, 0, nil, nil, errors.New("the viewBox is not four numbers")
		}
	} else {
		viewWidth = svgNumber(svgAttribute(svgHead, "width"), 64.0)
		viewHeight = svgNumber(svgAttribute(svgHead, "height"), 64.0)
	}
	if viewWidth <= 0 || viewHeight <= 0 {
		return 0, 0, 0, 0, nil, nil, errors.New("the view box is empty")
	}

	position := 0
	for {
		at := strings.Index(text[position:], "<linearGradient")
		if at < 0 {
			break
		}
		at += position
		closeTag := strings.IndexByte(text[at:], '>')
		if closeTag < 0 {
			return 0, 0, 0, 0, nil, nil, errors.New("a linearGradient tag is not closed")
		}
		tagEnd := at + closeTag
		head := text[at:tagEnd]
		gradient := svgGradient{
			id: svgAttribute(head, "id"),
			x1: svgNumber(svgAttribute(head, "x1"), 0.0),
			y1: svgNumber(svgAttribute(head, "y1"), 0.0),
			x2: svgNumber(svgAttribute(head, "x2"), 1.0),
			y2: svgNumber(svgAttribute(head, "y2"), 0.0),
		}
		limit := len(text)
		if end := strings.Index(text[tagEnd:], "</linearGradient>"); end >= 0 {
			limit = tagEnd + end
		}
		stopAt := tagEnd
		for stopAt < limit {
			found := strings.Index(text[stopAt:limit], "<stop")
			if found < 0 {
				break
			}
			stopAt += found
			stopEndRel := strings.IndexByte(text[stopAt:], '>')
			if stopEndRel < 0 || stopAt+stopEndRel > limit {
				break
			}
			stopEnd := stopAt + stopEndRel
			stopTag := text[stopAt:stopEnd]
			offset := svgNumber(svgAttribute(stopTag, "offset"), 0.0)
			if offset > 1.0 {
				offset /= 100.0
			}
			colour := svgParseColour(svgAttribute(stopTag, "stop-color"), svgColour{0, 0, 0, 1})
			colour.a = svgNumber(svgAttribute(stopTag, "stop-opacity"), 1.0)
			gradient.stops = append(gradient.stops, svgStop{offset: offset, colour: colour})
			stopAt = stopEnd + 1
		}
		sort.SliceStable(gradient.stops, func(i, j int) bool {
			return gradient.stops[i].offset < gradient.stops[j].offset
		})
		gradients = append(gradients, gradient)
		position = limit
	}

	position = 0
	for {
		at := strings.Index(text[position:], "<path")
		if at < 0 {
			break
		}
		at += position
		closeTag := strings.IndexByte(text[at:], '>')
		if closeTag < 0 {
			return 0, 0, 0, 0, nil, nil, errors.New("a path tag is not closed")
		}
		tagEnd := at + closeTag
		tag := text[at:tagEnd]
		position = tagEnd + 1
		data := svgAttribute(tag, "d")
		if data == "" {
			continue
		}
		subpaths, ok := svgParsePathData(data)
		if !ok {
			return 0, 0, 0, 0, nil, nil, errors.New("a path uses a command this rasteriser cannot read")
		}
		shape := svgShape{
			subpaths:     subpaths,
			fill:         svgParsePaint(svgAttribute(tag, "fill"), true),
			stroke:       svgParsePaint(svgAttribute(tag, "stroke"), false),
			fillOpacity:  svgNumber(svgAttribute(tag, "fill-opacity"), 1.0),
			strokeOpaque: svgNumber(svgAttribute(tag, "stroke-opacity"), 1.0),
			opacity:      svgNumber(svgAttribute(tag, "opacity"), 1.0),
			strokeWidth:  svgNumber(svgAttribute(tag, "stroke-width"), 1.0),
			minX:         1e30,
			minY:         1e30,
			maxX:         -1e30,
			maxY:         -1e30,
		}
		for _, path := range shape.subpaths {
			for _, point := range path {
				shape.minX = math.Min(shape.minX, point.x)
				shape.minY = math.Min(shape.minY, point.y)
				shape.maxX = math.Max(shape.maxX, point.x)
				shape.maxY = math.Max(shape.maxY, point.y)
			}
		}
		shapes = append(shapes, shape)
	}
	if len(shapes) == 0 {
		return 0, 0, 0, 0, nil, nil, errors.New("the SVG carries no path")
	}
	return viewX, viewY, viewWidth, viewHeight, gradients, shapes, nil
}

// rasterizeSVG draws the SVG at the icon tool's 256px canvas and returns it as
// an NRGBA image: transparent outside the mark, the gradients and strokes
// composited as the document states, four samples per pixel on each axis.
func rasterizeSVG(path string) (*image.NRGBA, error) {
	bytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open the logo: %w", err)
	}
	viewX, viewY, viewWidth, viewHeight, gradients, shapes, err := svgParse(string(bytes))
	if err != nil {
		return nil, fmt.Errorf("%s is not an SVG this tool can rasterise: %w", path, err)
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, svgCanvas, svgCanvas))
	extent := math.Max(viewWidth, viewHeight)
	scale := float64(svgCanvas) / extent
	offsetX := (float64(svgCanvas) - viewWidth*scale) * 0.5
	offsetY := (float64(svgCanvas) - viewHeight*scale) * 0.5

	for py := 0; py < svgCanvas; py++ {
		for px := 0; px < svgCanvas; px++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < svgSamples; sy++ {
				for sx := 0; sx < svgSamples; sx++ {
					targetX := (float64(px)+(float64(sx)+0.5)/svgSamples-offsetX)/scale + viewX
					targetY := (float64(py)+(float64(sy)+0.5)/svgSamples-offsetY)/scale + viewY
					result := svgColour{}
					for _, shape := range shapes {
						inside := false
						for _, polygon := range shape.subpaths {
							if len(polygon) >= 3 && svgPointInPolygon(polygon, targetX, targetY) {
								inside = true
								break
							}
						}
						if inside {
							if fill, ok := svgPaintColour(shape.fill, targetX, targetY, shape, gradients, shape.opacity*shape.fillOpacity); ok {
								svgComposite(&result, fill)
							}
						}
						if !shape.stroke.none && shape.strokeWidth > 0 {
							onStroke := false
							half := shape.strokeWidth * 0.5
							for _, polygon := range shape.subpaths {
								for i := 1; i < len(polygon) && !onStroke; i++ {
									if svgDistanceToSegment(targetX, targetY, polygon[i-1], polygon[i]) <= half {
										onStroke = true
									}
								}
								if onStroke {
									break
								}
							}
							if onStroke {
								if stroke, ok := svgPaintColour(shape.stroke, targetX, targetY, shape, gradients, shape.opacity*shape.strokeOpaque); ok {
									svgComposite(&result, stroke)
								}
							}
						}
					}
					sumR += result.r * result.a
					sumG += result.g * result.a
					sumB += result.b * result.a
					sumA += result.a
				}
			}
			if sumA > 1e-12 {
				canvas.SetNRGBA(px, py, color.NRGBA{
					R: uint8(math.Max(0, math.Min(255, sumR/sumA*255+0.5))),
					G: uint8(math.Max(0, math.Min(255, sumG/sumA*255+0.5))),
					B: uint8(math.Max(0, math.Min(255, sumB/sumA*255+0.5))),
					A: uint8(math.Max(0, math.Min(255, sumA/float64(svgSamples*svgSamples)*255+0.5))),
				})
			}
		}
	}
	return canvas, nil
}
