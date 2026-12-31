// Package icon draws a badge with a text on posters.
package icon

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // Posters can have any of these formats.
	"image/jpeg"
	_ "image/png"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp"
)

// The sizes of the badge on a poster that is 1000 pixels wide.
const (
	baseWidth = 1000
	margin    = 50
	height    = 150
	padding   = 42
	radius    = 34
	fontSize  = 92
	baseline  = 107
)

const (
	quality   = 92
	maxPixels = 50_000_000
	maxWidth  = 2000
)

// working is held while a poster is changed, since a large one needs a lot of
// memory.
var working sync.Mutex

// Positions has the places where the badge can be.
var Positions = []string{"top_left", "top_right", "bottom_left", "bottom_right"}

//go:embed Rubik-Bold.ttf
var fontFile []byte

var parseFont = sync.OnceValues(func() (*sfnt.Font, error) { return opentype.Parse(fontFile) })

// ColorPattern matches a color such as #b3261e.
var ColorPattern = regexp.MustCompile("^#[0-9a-fA-F]{6}$")

// Style is what the badge looks like.
type Style struct{ Position, Background, Color string }

// CanWrite reports whether the font has every character of the text.
func CanWrite(text string) bool {
	parsed, err := parseFont()
	if err != nil {
		return false
	}
	var buffer sfnt.Buffer
	for _, char := range text {
		if index, err := parsed.GlyphIndex(&buffer, char); err != nil || index == 0 {
			return false
		}
	}
	return true
}

// Draw returns the poster with a badge, as a JPEG. Small posters get larger, so
// that the text is sharp, and very large ones smaller.
func Draw(poster []byte, text string, style Style) ([]byte, error) {
	working.Lock()
	defer working.Unlock()
	background, err := parseColor(style.Background)
	if err != nil {
		return nil, err
	}
	foreground, err := parseColor(style.Color)
	if err != nil {
		return nil, err
	}
	original, err := decode(poster)
	if err != nil {
		return nil, err
	}
	canvas := scaled(original, min(max(original.Bounds().Dx(), baseWidth), maxWidth))
	size := canvas.Bounds().Size()
	unit := float64(size.X) / baseWidth

	parsed, err := parseFont()
	if err != nil {
		return nil, err
	}
	const available = baseWidth - 2*margin - 2*padding
	letters := float64(fontSize)
	face, width, err := measure(parsed, text, letters*unit)
	if err == nil && width > available*unit {
		letters *= available * unit / width
		face, width, err = measure(parsed, text, letters*unit)
	}
	if err != nil {
		return nil, err
	}

	left, top := margin*unit, margin*unit
	badge := width + 2*padding*unit
	if strings.HasSuffix(style.Position, "right") {
		left = float64(size.X) - margin*unit - badge
	}
	if strings.HasPrefix(style.Position, "bottom") {
		top = float64(size.Y) - (margin+height)*unit
	}
	fillRounded(canvas, left, top, badge, height*unit, radius*unit, background)
	// A smaller text stays in the middle of the badge.
	middle := (baseline - fontSize*0.35) + letters*0.35
	drawer := font.Drawer{
		Dst: canvas, Src: image.NewUniform(foreground), Face: face,
		Dot: fixed.Point26_6{X: fixed.Int26_6((left + padding*unit) * 64), Y: fixed.Int26_6((top + middle*unit) * 64)},
	}
	drawer.DrawString(text)
	return encode(canvas)
}

// Resize returns the poster with this width, as a JPEG.
func Resize(poster []byte, width int) ([]byte, error) {
	working.Lock()
	defer working.Unlock()
	original, err := decode(poster)
	if err != nil {
		return nil, err
	}
	return encode(scaled(original, width))
}

func measure(parsed *sfnt.Font, text string, size float64) (font.Face, float64, error) {
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, 0, err
	}
	return face, float64(font.MeasureString(face, text)) / 64, nil
}

func decode(data []byte) (image.Image, error) {
	info, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("read the poster: %w", err)
	}
	if info.Width < 1 || info.Height < 1 || info.Width > maxPixels/info.Height {
		return nil, errors.New("the poster is too large")
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("read the poster: %w", err)
	}
	return decoded, nil
}

func scaled(original image.Image, width int) *image.RGBA {
	bounds := original.Bounds()
	canvas := image.NewRGBA(image.Rect(0, 0, width, max(1, bounds.Dy()*width/bounds.Dx())))
	draw.Draw(canvas, canvas.Bounds(), image.Black, image.Point{}, draw.Src)
	if width == bounds.Dx() {
		draw.Draw(canvas, canvas.Bounds(), original, bounds.Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(canvas, canvas.Bounds(), original, bounds, draw.Over, nil)
	}
	return canvas
}

func encode(canvas image.Image) ([]byte, error) {
	var out bytes.Buffer
	err := jpeg.Encode(&out, canvas, &jpeg.Options{Quality: quality})
	return out.Bytes(), err
}

func parseColor(text string) (color.RGBA, error) {
	if !ColorPattern.MatchString(text) {
		return color.RGBA{}, errors.New("a color must look like #b3261e")
	}
	n, err := strconv.ParseUint(text[1:], 16, 32)
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}, err
}

func fillRounded(canvas *image.RGBA, left, top, width, height, radius float64, fill color.Color) {
	// How far the control points of a curve are from the corner, so that it looks
	// like a quarter of a circle.
	const curve = 1 - 0.5522847
	size := canvas.Bounds().Size()
	shape := vector.NewRasterizer(size.X, size.Y)
	x := func(offset float64) float32 { return float32(left + offset) }
	y := func(offset float64) float32 { return float32(top + offset) }
	near := radius * curve
	shape.MoveTo(x(radius), y(0))
	shape.LineTo(x(width-radius), y(0))
	shape.CubeTo(x(width-near), y(0), x(width), y(near), x(width), y(radius))
	shape.LineTo(x(width), y(height-radius))
	shape.CubeTo(x(width), y(height-near), x(width-near), y(height), x(width-radius), y(height))
	shape.LineTo(x(radius), y(height))
	shape.CubeTo(x(near), y(height), x(0), y(height-near), x(0), y(height-radius))
	shape.LineTo(x(0), y(radius))
	shape.CubeTo(x(0), y(near), x(near), y(0), x(radius), y(0))
	shape.ClosePath()
	shape.Draw(canvas, canvas.Bounds(), image.NewUniform(fill), image.Point{})
}
