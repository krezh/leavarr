package icon

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func poster(t *testing.T, width, height int) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := range canvas.Pix {
		canvas.Pix[i] = 255
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func close(a, b color.Color) bool {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	near := func(a, b uint32) bool { return max(a, b)-min(a, b) < 12<<8 }
	return near(r1, r2) && near(g1, g2) && near(b1, b2)
}

func TestDraw(t *testing.T) {
	red := color.RGBA{0xb3, 0x26, 0x1e, 255}
	for name, test := range map[string]struct {
		width, height   int
		text, position  string
		badge, noBadge  image.Point
		wantWidth, tall int
	}{
		"top left":     {1000, 1500, "Leaves 8 Jan", "top_left", image.Pt(70, 125), image.Pt(930, 125), 1000, 1500},
		"top right":    {1000, 1500, "Leaves 8 Jan", "top_right", image.Pt(930, 125), image.Pt(70, 125), 1000, 1500},
		"bottom left":  {1000, 1500, "Leaves 8 Jan", "bottom_left", image.Pt(70, 1375), image.Pt(930, 1375), 1000, 1500},
		"bottom right": {1000, 1500, "Leaves 8 Jan", "bottom_right", image.Pt(930, 1375), image.Pt(70, 1375), 1000, 1500},
		"large":        {2000, 3000, "Leaves 8 Jan", "top_left", image.Pt(140, 250), image.Pt(1860, 250), 2000, 3000},
		"very large":   {4000, 6000, "Leaves 8 Jan", "top_left", image.Pt(140, 250), image.Pt(1860, 250), 2000, 3000},
		"small":        {200, 300, "Leaves 8 Jan", "top_left", image.Pt(70, 125), image.Pt(930, 125), 1000, 1500},
		"long text":    {1000, 1500, "This title leaves the library on {date}", "top_left", image.Pt(930, 125), image.Pt(980, 125), 1000, 1500},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := Draw(poster(t, test.width, test.height), test.text, Style{test.position, "#b3261e", "#FFFFFF"})
			if err != nil {
				t.Fatal(err)
			}
			got, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if size := got.Bounds().Size(); size != image.Pt(test.wantWidth, test.tall) {
				t.Errorf("size = %v", size)
			}
			if c := got.At(test.badge.X, test.badge.Y); !close(c, red) {
				t.Errorf("the badge isn't there: %v", c)
			}
			if c := got.At(test.noBadge.X, test.noBadge.Y); !close(c, color.White) {
				t.Errorf("something is next to the badge: %v", c)
			}
		})
	}
	for name, data := range map[string][]byte{"text": []byte("no image"), "nothing": nil} {
		if _, err := Draw(data, "Leaves", Style{"top_left", "#b3261e", "#ffffff"}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := Draw(poster(t, 10, 15), "Leaves", Style{"top_left", "red", "#ffffff"}); err == nil {
		t.Error("the color is valid")
	}
}

func TestCanWrite(t *testing.T) {
	for text, want := range map[string]bool{"Försvinner 8 Jan": true, "Уйдёт": true, "消える": false, "🔥": false} {
		if CanWrite(text) != want {
			t.Errorf("%q = %v", text, !want)
		}
	}
}

func TestResize(t *testing.T) {
	data, err := Resize(poster(t, 1000, 1500), 400)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || info.Width != 400 || info.Height != 600 {
		t.Errorf("size = %+v, %v", info, err)
	}
}
