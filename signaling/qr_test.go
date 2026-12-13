package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderQRSVG_BasicAndVersions(t *testing.T) {
	cases := []string{
		"https://victorhugo.info/tapin",
		"https://victorhugo.info/tapin?l=padaria-sol",
		"https://victorhugo.info/tapin?l=mercado-do-bairro-centro-penha-rj-2026",
	}

	zbar, _ := exec.LookPath("zbarimg")

	for _, url := range cases {
		svg, err := RenderQRSVG(url)
		if err != nil {
			t.Fatalf("RenderQRSVG(%q) erro: %v", url, err)
		}
		if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
			t.Fatalf("SVG inválido para %q", url)
		}

		// Se zbarimg estiver disponível na máquina, renderiza a matriz em PNG e
		// decodifica de verdade com um leitor real de QR Code!
		if zbar != "" {
			grid, err := EncodeQR(url)
			if err != nil {
				t.Fatalf("EncodeQR(%q) erro: %v", url, err)
			}
			const quiet = 4
			const scale = 6
			n := len(grid)
			size := (n + quiet*2) * scale
			img := image.NewGray(image.Rect(0, 0, size, size))
			for y := 0; y < size; y++ {
				for x := 0; x < size; x++ {
					img.SetGray(x, y, color.Gray{Y: 255})
				}
			}
			for gy := 0; gy < n; gy++ {
				for gx := 0; gx < n; gx++ {
					if !grid[gy][gx] {
						continue
					}
					for dy := 0; dy < scale; dy++ {
						for dx := 0; dx < scale; dx++ {
							img.SetGray((gx+quiet)*scale+dx, (gy+quiet)*scale+dy, color.Gray{Y: 0})
						}
					}
				}
			}
			pngPath := filepath.Join(t.TempDir(), "qr.png")
			f, err := os.Create(pngPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			_ = f.Close()

			out, err := exec.Command(zbar, "--quiet", "--raw", pngPath).CombinedOutput()
			if err != nil {
				t.Fatalf("zbarimg falhou para %q: %v (%s)", url, err, string(out))
			}
			decoded := strings.TrimSpace(string(out))
			if decoded != url {
				t.Fatalf("QR decodificado != esperado: got %q, want %q", decoded, url)
			}
		}
	}
}

func TestEncodeQR_Errors(t *testing.T) {
	if _, err := EncodeQR(""); err == nil {
		t.Fatal("esperava erro para string vazia")
	}
	if _, err := EncodeQR(strings.Repeat("a", 120)); err == nil {
		t.Fatal("esperava erro para payload acima de 106 bytes")
	}
}
