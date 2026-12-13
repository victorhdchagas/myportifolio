// Gerador de QR Code em Go puro (zero dependências externas).
// Implementa ISO/IEC 18004 em modo Byte, correção de erro nível M, versões 1–6
// (até 106 bytes — suficiente para https://victorhugo.info/tapin?l=<slug>).
package main

import (
	"errors"
	"fmt"
	"strings"
)

type qrVersionSpec struct {
	version    int
	size       int
	dataTotal  int
	blocks     int
	ecPerBlock int
	align      []int
}

// Tabelas ISO/IEC 18004 para nível M, versões 1..6.
var qrVersionsM = []qrVersionSpec{
	{version: 1, size: 21, dataTotal: 16, blocks: 1, ecPerBlock: 10, align: nil},
	{version: 2, size: 25, dataTotal: 28, blocks: 1, ecPerBlock: 16, align: []int{6, 18}},
	{version: 3, size: 29, dataTotal: 44, blocks: 1, ecPerBlock: 26, align: []int{6, 22}},
	{version: 4, size: 33, dataTotal: 64, blocks: 2, ecPerBlock: 18, align: []int{6, 26}},
	{version: 5, size: 37, dataTotal: 86, blocks: 2, ecPerBlock: 24, align: []int{6, 30}},
	{version: 6, size: 41, dataTotal: 108, blocks: 4, ecPerBlock: 16, align: []int{6, 34}},
}

// EncodeQR gera a matriz booleana (true = módulo escuro) de um QR Code nível M.
func EncodeQR(text string) ([][]bool, error) {
	raw := []byte(text)
	if len(raw) == 0 {
		return nil, errors.New("texto vazio para QR")
	}

	var spec qrVersionSpec
	found := false
	for _, v := range qrVersionsM {
		// Overhead modo byte (v1..v9): 4 bits modo + 8 bits tamanho = 12 bits (+4 terminador = 2 bytes)
		if len(raw) <= v.dataTotal-2 {
			spec = v
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("texto excede capacidade máxima do QR (%d > 106 bytes)", len(raw))
	}

	// 1. Monta fluxo de bits (modo Byte 0100 + tamanho 8 bits + payload + terminador + padding)
	bits := make([]byte, 0, spec.dataTotal*8)
	appendBits := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>i)&1))
		}
	}
	appendBits(0b0100, 4)
	appendBits(len(raw), 8)
	for _, b := range raw {
		appendBits(int(b), 8)
	}
	maxBits := spec.dataTotal * 8
	for i := 0; i < 4 && len(bits) < maxBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}
	data := make([]byte, 0, spec.dataTotal)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			b = (b << 1) | bits[i+j]
		}
		data = append(data, b)
	}
	padBytes := []byte{0xEC, 0x11}
	for i := 0; len(data) < spec.dataTotal; i++ {
		data = append(data, padBytes[i%2])
	}

	// 2. Divide em blocos e calcula Reed-Solomon sobre GF(256) (polinômio 0x11D)
	dataPerBlock := spec.dataTotal / spec.blocks
	dataBlocks := make([][]byte, spec.blocks)
	ecBlocks := make([][]byte, spec.blocks)
	gen := rsGeneratorPoly(spec.ecPerBlock)
	for b := 0; b < spec.blocks; b++ {
		blk := data[b*dataPerBlock : (b+1)*dataPerBlock]
		dataBlocks[b] = blk
		ecBlocks[b] = rsRemainder(blk, gen)
	}

	// Intercala codewords de dados e de correção
	codewords := make([]byte, 0, spec.dataTotal+spec.blocks*spec.ecPerBlock)
	for i := 0; i < dataPerBlock; i++ {
		for b := 0; b < spec.blocks; b++ {
			codewords = append(codewords, dataBlocks[b][i])
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for b := 0; b < spec.blocks; b++ {
			codewords = append(codewords, ecBlocks[b][i])
		}
	}

	// 3. Monta matriz base com padrões fixos (finders, separadores, timing, alignment, dark module)
	n := spec.size
	base := make([][]bool, n)
	isFunc := make([][]bool, n)
	for y := 0; y < n; y++ {
		base[y] = make([]bool, n)
		isFunc[y] = make([]bool, n)
	}
	setFunc := func(x, y int, dark bool) {
		if x >= 0 && x < n && y >= 0 && y < n {
			base[y][x] = dark
			isFunc[y][x] = true
		}
	}

	// Padrões de localização (finders) + separador branco
	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				dist := maxInt(absInt(dx), absInt(dy))
				dark := dist != 2 && dist != 4
				setFunc(cx+dx, cy+dy, dark)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(n-4, 3)
	drawFinder(3, n-4)

	// Timing patterns
	for i := 0; i < n; i++ {
		if !isFunc[6][i] {
			setFunc(i, 6, i%2 == 0)
		}
		if !isFunc[i][6] {
			setFunc(6, i, i%2 == 0)
		}
	}

	// Alignment patterns
	for _, ay := range spec.align {
		for _, ax := range spec.align {
			if (ax == 6 && ay == 6) || (ax == 6 && ay == n-7) || (ax == n-7 && ay == 6) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					dist := maxInt(absInt(dx), absInt(dy))
					setFunc(ax+dx, ay+dy, dist != 1)
				}
			}
		}
	}

	// Reserva áreas de formato e dark module
	for i := 0; i <= 8; i++ {
		if i != 6 {
			setFunc(8, i, false)
			setFunc(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFunc(n-1-i, 8, false)
	}
	for i := 0; i < 7; i++ {
		setFunc(8, n-1-i, false)
	}
	setFunc(8, n-8, true) // dark module obrigatório

	// 4. Preenche os bits de dados no zigue-zague padrão (direita -> esquerda)
	bitIdx := 0
	totalDataBits := len(codewords) * 8
	upward := true
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5 // pula a coluna de timing
		}
		for step := 0; step < n; step++ {
			y := step
			if upward {
				y = n - 1 - step
			}
			for dx := 0; dx < 2; dx++ {
				x := right - dx
				if isFunc[y][x] {
					continue
				}
				var dark bool
				if bitIdx < totalDataBits {
					dark = ((codewords[bitIdx>>3] >> (7 - (bitIdx & 7))) & 1) != 0
					bitIdx++
				}
				base[y][x] = dark
			}
		}
		upward = !upward
	}

	// 5. Escolhe a melhor máscara (0..7) segundo a penalidade padrão
	bestPenalty := 1 << 30
	var bestGrid [][]bool
	for mask := 0; mask < 8; mask++ {
		grid := cloneGrid(base)
		applyMask(grid, isFunc, mask)
		drawFormatBits(grid, mask)
		p := qrPenalty(grid)
		if p < bestPenalty {
			bestPenalty = p
			bestGrid = grid
		}
	}

	return bestGrid, nil
}

// RenderQRSVG gera um SVG leve e nítido (com margem branca de 4 módulos).
func RenderQRSVG(text string) (string, error) {
	grid, err := EncodeQR(text)
	if err != nil {
		return "", err
	}
	const quiet = 4
	n := len(grid)
	total := n + quiet*2

	var sb strings.Builder
	fmt.Fprintf(&sb,
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="320" height="320" shape-rendering="crispEdges" role="img" aria-label="QR Code">`,
		total, total,
	)
	fmt.Fprintf(&sb, `<rect width="%d" height="%d" fill="#ffffff"/>`, total, total)
	sb.WriteString(`<path fill="#111114" d="`)
	for y := 0; y < n; y++ {
		x := 0
		for x < n {
			if !grid[y][x] {
				x++
				continue
			}
			start := x
			for x < n && grid[y][x] {
				x++
			}
			fmt.Fprintf(&sb, "M%d %dh%dv1h-%dz", start+quiet, y+quiet, x-start, x-start)
		}
	}
	sb.WriteString(`"/></svg>`)
	return sb.String(), nil
}

func gfMul(x, y byte) byte {
	var z byte
	for i := 7; i >= 0; i-- {
		if (z & 0x80) != 0 {
			z = (z << 1) ^ 0x1D
		} else {
			z <<= 1
		}
		if ((y >> i) & 1) != 0 {
			z ^= x
		}
	}
	return z
}

func rsGeneratorPoly(degree int) []byte {
	res := make([]byte, degree)
	res[degree-1] = 1
	var root byte = 1
	for i := 0; i < degree; i++ {
		for j := 0; j < degree; j++ {
			res[j] = gfMul(res[j], root)
			if j+1 < degree {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return res
}

func rsRemainder(data, gen []byte) []byte {
	rem := make([]byte, len(gen))
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[len(rem)-1] = 0
		for i, g := range gen {
			rem[i] ^= gfMul(g, factor)
		}
	}
	return rem
}

func cloneGrid(src [][]bool) [][]bool {
	out := make([][]bool, len(src))
	for i := range src {
		out[i] = make([]bool, len(src[i]))
		copy(out[i], src[i])
	}
	return out
}

func applyMask(grid, isFunc [][]bool, mask int) {
	n := len(grid)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if isFunc[y][x] {
				continue
			}
			var inv bool
			switch mask {
			case 0:
				inv = (x+y)%2 == 0
			case 1:
				inv = y%2 == 0
			case 2:
				inv = x%3 == 0
			case 3:
				inv = (x+y)%3 == 0
			case 4:
				inv = (y/2+x/3)%2 == 0
			case 5:
				inv = (x*y)%2+(x*y)%3 == 0
			case 6:
				inv = ((x*y)%2+(x*y)%3)%2 == 0
			case 7:
				inv = ((x+y)%2+(x*y)%3)%2 == 0
			}
			if inv {
				grid[y][x] = !grid[y][x]
			}
		}
	}
}

func drawFormatBits(grid [][]bool, mask int) {
	// Nível M = 00 (2 bits) + mask (3 bits)
	data := mask & 0b111
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412

	n := len(grid)
	bit := func(i int) bool { return ((bits >> i) & 1) != 0 }

	// Primeira cópia (ao redor do finder superior esquerdo)
	for i := 0; i <= 5; i++ {
		grid[i][8] = bit(i)
	}
	grid[7][8] = bit(6)
	grid[8][8] = bit(7)
	grid[8][7] = bit(8)
	for i := 9; i < 15; i++ {
		grid[8][14-i] = bit(i)
	}

	// Segunda cópia (inferior esquerdo e superior direito)
	for i := 0; i < 8; i++ {
		grid[8][n-1-i] = bit(i)
	}
	for i := 8; i < 15; i++ {
		grid[n-15+i][8] = bit(i)
	}
}

func qrPenalty(grid [][]bool) int {
	n := len(grid)
	score := 0

	// Regra 1: sequências >= 5 da mesma cor em linha/coluna
	for y := 0; y < n; y++ {
		runColor := grid[y][0]
		runLen := 1
		for x := 1; x < n; x++ {
			if grid[y][x] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + (runLen - 5)
				}
				runColor = grid[y][x]
				runLen = 1
			}
		}
		if runLen >= 5 {
			score += 3 + (runLen - 5)
		}
	}
	for x := 0; x < n; x++ {
		runColor := grid[0][x]
		runLen := 1
		for y := 1; y < n; y++ {
			if grid[y][x] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + (runLen - 5)
				}
				runColor = grid[y][x]
				runLen = 1
			}
		}
		if runLen >= 5 {
			score += 3 + (runLen - 5)
		}
	}

	// Regra 2: blocos 2x2 da mesma cor
	for y := 0; y < n-1; y++ {
		for x := 0; x < n-1; x++ {
			c := grid[y][x]
			if grid[y][x+1] == c && grid[y+1][x] == c && grid[y+1][x+1] == c {
				score += 3
			}
		}
	}

	// Regra 4: proporção de módulos escuros vs 50%
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if grid[y][x] {
				dark++
			}
		}
	}
	total := n * n
	k := absInt(dark*20-total*10) / total
	score += k * 10
	return score
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
