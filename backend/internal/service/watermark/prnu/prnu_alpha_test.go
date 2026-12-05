package prnu

import (
	"image"
	"image/color"
	"testing"
)

func TestEmbedWritesOpaqueAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	src.SetNRGBA(3, 4, color.NRGBA{R: 10, G: 20, B: 30, A: 0})
	out := Embed(src, GenerateMarker("aa", 1))
	_, _, _, a := out.At(3, 4).RGBA()
	if a>>8 != 255 {
		t.Fatalf("PRNU embed alpha=%d; embedding must keep the pixel opaque", a>>8)
	}
}
