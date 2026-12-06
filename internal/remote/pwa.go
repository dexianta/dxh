package remote

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"sync"
)

const pwaIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#1d222c"/>
      <stop offset="100%" stop-color="#111419"/>
    </linearGradient>
    <linearGradient id="gem" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#d2a8ff"/>
      <stop offset="100%" stop-color="#79c0ff"/>
    </linearGradient>
  </defs>
  <rect width="512" height="512" rx="112" fill="url(#bg)"/>
  <polygon points="256,88 424,256 256,424 88,256" fill="none" stroke="url(#gem)" stroke-width="30" stroke-linejoin="round"/>
  <polygon points="256,164 348,256 256,348 164,256" fill="url(#gem)"/>
</svg>`

var (
	pwaIconsOnce sync.Once
	pwaIcon180   []byte
	pwaIcon192   []byte
	pwaIcon512   []byte
	pwaIconMask  []byte
)

func ensurePWAIcons() {
	pwaIconsOnce.Do(func() {
		pwaIcon180 = renderPWAIconPNG(180, false)
		pwaIcon192 = renderPWAIconPNG(192, false)
		pwaIcon512 = renderPWAIconPNG(512, false)
		pwaIconMask = renderPWAIconPNG(512, true)
	})
}

// renderPWAIconPNG renders a crisp anti-aliased `◈` geometric emblem on the dark dxh canvas.
// When maskable is true, the emblem sits cleanly inside Android's 80% safe zone on a full-bleed fill.
func renderPWAIconPNG(size int, maskable bool) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx := float64(size) / 2.0
	cy := float64(size) / 2.0
	s := float64(size)

	// Scale down slightly for Android maskable safe zone.
	scale := 1.0
	if maskable {
		scale = 0.78
	}
	outerR := s * 0.33 * scale
	strokeHalf := s * 0.032 * scale
	innerR := s * 0.17 * scale

	// Subtle rounded-square border radius for non-maskable icons (still opaque dark fill behind).
	for y := 0; y < size; y++ {
		fy := float64(y) + 0.5
		dy := math.Abs(fy - cy)
		for x := 0; x < size; x++ {
			fx := float64(x) + 0.5
			dx := math.Abs(fx - cx)

			// Smooth dark diagonal gradient background (#1d222c -> #111419).
			t := (fx + fy) / (2.0 * s)
			br := lerp(29, 17, t)
			bg := lerp(34, 20, t)
			bb := lerp(44, 25, t)

			// L1 distance defines the crisp 45-degree diamond (◈).
			l1 := dx + dy
			ringDist := math.Abs(l1 - outerR)
			innerDist := l1 - innerR

			// Anti-aliased coverage (1.2px feather).
			ringAlpha := clamp01((strokeHalf + 0.8 - ringDist) / 1.6)
			innerAlpha := clamp01((0.8 - innerDist) / 1.6)
			alpha := math.Max(ringAlpha, innerAlpha)

			if alpha > 0 {
				// Lavender (#d2a8ff) -> Sky Blue (#79c0ff) gradient across the emblem.
				gt := clamp01((fx - (cx - outerR)) / (2.0 * outerR))
				fr := lerp(210, 121, gt)
				fg := lerp(168, 192, gt)
				fb := lerp(255, 255, gt)

				br = br*(1-alpha) + fr*alpha
				bg = bg*(1-alpha) + fg*alpha
				bb = bb*(1-alpha) + fb*alpha
			}

			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(math.Round(br)),
				G: uint8(math.Round(bg)),
				B: uint8(math.Round(bb)),
				A: 255,
			})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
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

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/manifest.webmanifest")
	if err != nil {
		http.Error(w, "manifest unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/sw.js")
	if err != nil {
		http.Error(w, "service worker unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Service-Worker-Allowed", "/")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handleJsQR(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/jsqr.min.js")
	if err != nil {
		http.Error(w, "qr decoder unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handleIconSVG(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(pwaIconSVG))
}

func (s *Server) handleIconPNG(size int, maskable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ensurePWAIcons()
		var data []byte
		switch {
		case maskable:
			data = pwaIconMask
		case size == 180:
			data = pwaIcon180
		case size == 192:
			data = pwaIcon192
		default:
			data = pwaIcon512
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	}
}
