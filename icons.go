package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"

	"github.com/wwhsaber/surge-vif-lockdown/internal/lockdown"
)

// trayIconForState renders a crisp 36x36 (@2x Retina) shield icon for the macOS menu bar.
// Returns PNG bytes and whether macOS should treat the image as a monochrome template icon.
func trayIconForState(state lockdown.State) ([]byte, bool) {
	switch state {
	case lockdown.StateBlocked:
		// Apple System Red alert shield (non-template so it stands out immediately)
		return renderShieldPNG(36, color.NRGBA{R: 255, G: 69, B: 58, A: 255}, true, glyphExclamation), false
	case lockdown.StateProtected:
		// Apple System Green shield with keyhole (non-template so protected state is visibly green)
		return renderShieldPNG(36, color.NRGBA{R: 48, G: 209, B: 88, A: 255}, true, glyphLock), false
	case lockdown.StateRecoverable, lockdown.StatePartial:
		// Apple System Orange warning shield
		return renderShieldPNG(36, color.NRGBA{R: 255, G: 159, B: 10, A: 255}, true, glyphExclamation), false
	default:
		// Hollow monochrome outline shield when unlocked (template icon adapts to light/dark menu bar)
		return renderShieldPNG(36, color.NRGBA{R: 0, G: 0, B: 0, A: 255}, false, glyphNone), true
	}
}

type shieldGlyph int

const (
	glyphNone shieldGlyph = iota
	glyphLock
	glyphExclamation
)

// shieldSDF returns signed distance (in normalized [-1, 1] coordinates, negative inside)
// to a classic symmetric shield silhouette.
func shieldSDF(nx, ny float64) float64 {
	ax := math.Abs(nx)
	// Top edge: y = -0.78, slightly arched
	topY := -0.78 + 0.08*ax*ax
	dTop := topY - ny

	// Side width narrows gently from top to mid, then tapers to bottom point (0, 0.84)
	var halfW float64
	if ny <= 0.05 {
		halfW = 0.68 - 0.04*(ny+0.78)
	} else {
		t := (ny - 0.05) / (0.84 - 0.05)
		if t > 1 {
			t = 1
		}
		halfW = 0.647 * (1 - math.Pow(t, 1.35))
	}
	dSide := ax - halfW
	dBottom := ny - 0.84

	return math.Max(dTop, math.Max(dSide, dBottom))
}

func renderShieldPNG(size int, fill color.NRGBA, solid bool, glyph shieldGlyph) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := float64(size) / 2.0
	aa := 2.2 / float64(size) // anti-aliasing feather in normalized space

	for y := 0; y < size; y++ {
		ny := (float64(y) + 0.5 - half) / half
		for x := 0; x < size; x++ {
			nx := (float64(x) + 0.5 - half) / half
			d := shieldSDF(nx, ny)

			var alpha float64
			if solid {
				alpha = smoothstep(aa, -aa, d)
			} else {
				// Crisp outline ring
				ring := math.Abs(d+0.09) - 0.09
				alpha = smoothstep(aa, -aa, ring)
			}

			if alpha > 0 && glyph != glyphNone {
				cut := glyphCutout(nx, ny, glyph, aa)
				alpha *= (1 - cut)
			}

			if alpha <= 0 {
				continue
			}
			a := uint8(math.Round(alpha * float64(fill.A)))
			img.SetNRGBA(x, y, color.NRGBA{R: fill.R, G: fill.G, B: fill.B, A: a})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func glyphCutout(nx, ny float64, glyph shieldGlyph, aa float64) float64 {
	switch glyph {
	case glyphLock:
		// Checkmark / lock keyhole in center of shield
		// Circle head at (0, -0.14), radius 0.17
		dCircle := math.Hypot(nx, ny+0.14) - 0.17
		// Vertical slot from y=-0.04 to y=0.34, half-width 0.085
		dSlot := math.Max(math.Abs(nx)-0.085, math.Max(-0.04-ny, ny-0.34))
		d := math.Min(dCircle, dSlot)
		return smoothstep(aa, -aa, d)
	case glyphExclamation:
		// Bar from y=-0.38 to y=0.12, half-width 0.09
		dBar := math.Max(math.Abs(nx)-0.09, math.Max(-0.38-ny, ny-0.12))
		// Dot at (0, 0.34), radius 0.10
		dDot := math.Hypot(nx, ny-0.34) - 0.10
		d := math.Min(dBar, dDot)
		return smoothstep(aa, -aa, d)
	default:
		return 0
	}
}

func smoothstep(edge0, edge1, x float64) float64 {
	t := (x - edge0) / (edge1 - edge0)
	if t < 0 {
		return 0
	}
	if t > 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}
