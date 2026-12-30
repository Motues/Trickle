// Package qrcode implements a minimal QR Code encoder (byte mode, error
// correction level M, versions 1 through 15) using only the standard library.
//
// Trickle's authenticator setup needs a QR code that works completely offline:
// no external service and no C library. This encoder covers the short otpauth
// URIs the dashboard produces, which stay well below the 412-byte capacity of
// version 15 at level M.
package qrcode

import (
	"errors"
	"fmt"
	"strings"
)

// ErrTooLong is returned when the input does not fit in version 15 at
// error correction level M.
var ErrTooLong = errors.New("qrcode: data too long")

const maxVersion = 15

// Level M tables, indexed by version (index 0 is unused).
var (
	eccCodewordsPerBlock = [maxVersion + 1]int{0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24}
	numErrorBlocks       = [maxVersion + 1]int{0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10}
)

// Code is one encoded QR Code matrix. Modules is stored row-major with a
// separate size; true means a dark module.
type Code struct {
	Version int
	Mask    int
	Size    int
	Modules []bool
}

// Dark reports whether the module at (x, y) is dark.
func (c *Code) Dark(x, y int) bool {
	if x < 0 || y < 0 || x >= c.Size || y >= c.Size {
		return false
	}
	return c.Modules[y*c.Size+x]
}

// Encode encodes text as a single byte-mode QR Code at error correction level
// M, choosing the smallest version that fits.
func Encode(text string) (*Code, error) {
	return EncodeBytes([]byte(text))
}

// EncodeBytes encodes raw bytes as a single byte-mode QR Code at error
// correction level M.
func EncodeBytes(data []byte) (*Code, error) {
	return encodeBytes(data, -1)
}

func encodeBytes(data []byte, forceMask int) (*Code, error) {
	if len(data) > 0xFFFF {
		return nil, ErrTooLong
	}

	version, dataCapacityBits, err := selectVersion(len(data))
	if err != nil {
		return nil, err
	}
	codewords := makeDataCodewords(data, version, dataCapacityBits)
	allCodewords := addECCAndInterleave(codewords, version)

	size := version*4 + 17
	modules := newMatrix(size)
	isFunction := newMatrix(size)

	drawFunctionPatterns(modules, isFunction, version)

	// Mark the format information cells as function modules before placing the
	// data so the zigzag walk skips them. Their values are written after the
	// mask is selected.
	markFormatCells(isFunction, size)
	// The dark module is always set and is part of the format area.
	modules[(size-8)*size+8] = true

	drawCodewords(modules, isFunction, size, allCodewords)

	bestMask := 0
	bestPenalty := int(^uint(0) >> 1)
	var bestModules []bool
	for mask := 0; mask < 8; mask++ {
		if forceMask >= 0 && mask != forceMask {
			continue
		}
		candidate := append([]bool(nil), modules...)
		applyMask(candidate, isFunction, size, mask)
		drawFormatBits(candidate, size, mask)
		penalty := penaltyScore(candidate, size)
		if penalty < bestPenalty {
			bestPenalty = penalty
			bestMask = mask
			bestModules = candidate
		}
	}
	return &Code{Version: version, Mask: bestMask, Size: size, Modules: bestModules}, nil
}

// SVG renders the QR Code as a compact SVG with a four-module quiet zone.
// scale is the number of SVG units per module and must be positive; values
// below 1 use 1. A single path keeps the output small enough for a data URL.
func (c *Code) SVG(scale int) (string, error) {
	if c == nil || c.Size <= 0 {
		return "", errors.New("qrcode: empty code")
	}
	if scale <= 0 {
		scale = 1
	}
	const quiet = 4
	dim := (c.Size + quiet*2) * scale
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, dim, dim)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, dim, dim)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if !c.Dark(x, y) {
				continue
			}
			fmt.Fprintf(&b, "M%d %dh%dv%dh-%dz", (x+quiet)*scale, (y+quiet)*scale, scale, scale, scale)
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

func newMatrix(size int) []bool { return make([]bool, size*size) }

func setModule(m []bool, size, x, y int, dark bool) {
	if x < 0 || y < 0 || x >= size || y >= size {
		return
	}
	m[y*size+x] = dark
}

func setFunction(m, fn []bool, size, x, y int, dark bool) {
	if x < 0 || y < 0 || x >= size || y >= size {
		return
	}
	m[y*size+x] = dark
	fn[y*size+x] = true
}

func selectVersion(length int) (version, capacityBits int, err error) {
	for v := 1; v <= maxVersion; v++ {
		countBits := 8
		if v >= 10 {
			countBits = 16
		}
		dataCodewords := numRawDataModules(v)/8 - eccCodewordsPerBlock[v]*numErrorBlocks[v]
		capacity := dataCodewords * 8
		required := 4 + countBits + length*8
		if required <= capacity {
			return v, capacity, nil
		}
	}
	return 0, 0, ErrTooLong
}

// numRawDataModules returns the module count available for data and error
// correction, including the remainder bits, before dividing by 8.
func numRawDataModules(ver int) int {
	result := (16*ver+128)*ver + 64
	if ver >= 2 {
		numAlign := ver/7 + 2
		result -= (25*numAlign-10)*numAlign - 55
		if ver >= 7 {
			result -= 36
		}
	}
	return result
}

func makeDataCodewords(data []byte, version, capacityBits int) []byte {
	var bits []bool
	appendBits := func(val uint32, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, (val>>uint(i))&1 != 0)
		}
	}
	appendBits(0x4, 4) // byte mode
	if version >= 10 {
		appendBits(uint32(len(data)), 16)
	} else {
		appendBits(uint32(len(data)), 8)
	}
	for _, b := range data {
		appendBits(uint32(b), 8)
	}
	// Terminator: up to four zero bits.
	for i := 0; i < 4 && len(bits) < capacityBits; i++ {
		bits = append(bits, false)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, false)
	}
	codewords := make([]byte, 0, capacityBits/8)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			b <<= 1
			if bits[i+j] {
				b |= 1
			}
		}
		codewords = append(codewords, b)
	}
	for pad := byte(0xEC); len(codewords) < capacityBits/8; pad ^= 0xEC ^ 0x11 {
		codewords = append(codewords, pad)
	}
	return codewords
}

func addECCAndInterleave(data []byte, version int) []byte {
	blockEccLen := eccCodewordsPerBlock[version]
	numBlocks := numErrorBlocks[version]
	rawCodewords := numRawDataModules(version) / 8
	numShortBlocks := numBlocks - rawCodewords%numBlocks
	shortBlockLen := rawCodewords / numBlocks

	divisor := reedSolomonDivisor(blockEccLen)
	blocks := make([][]byte, numBlocks)
	k := 0
	for i := 0; i < numBlocks; i++ {
		dataLen := shortBlockLen - blockEccLen
		if i >= numShortBlocks {
			dataLen++
		}
		dat := data[k : k+dataLen]
		k += dataLen
		block := make([]byte, shortBlockLen+1)
		copy(block, dat)
		ecc := reedSolomonRemainder(dat, divisor)
		copy(block[len(block)-blockEccLen:], ecc)
		blocks[i] = block
	}

	result := make([]byte, 0, rawCodewords)
	for i := 0; i < shortBlockLen+1; i++ {
		for j := 0; j < numBlocks; j++ {
			if i == shortBlockLen-blockEccLen && j < numShortBlocks {
				// Skip the padding byte inserted in short blocks.
				continue
			}
			if i < len(blocks[j]) {
				result = append(result, blocks[j][i])
			}
		}
	}
	return result
}

func gfMul(x, y byte) byte {
	z := 0
	a := int(x)
	for i := 7; i >= 0; i-- {
		z = (z << 1) ^ ((z >> 7) * 0x11D)
		z ^= ((int(y) >> uint(i)) & 1) * a
	}
	return byte(z)
}

func reedSolomonDivisor(degree int) []byte {
	result := make([]byte, degree)
	result[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := 0; j < len(result); j++ {
			result[j] = gfMul(result[j], root)
			if j+1 < len(result) {
				result[j] ^= result[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return result
}

func reedSolomonRemainder(data, divisor []byte) []byte {
	result := make([]byte, len(divisor))
	for _, b := range data {
		factor := b ^ result[0]
		copy(result, result[1:])
		result[len(result)-1] = 0
		for i := range result {
			result[i] ^= gfMul(divisor[i], factor)
		}
	}
	return result
}

func alignmentPositions(ver int) []int {
	if ver == 1 {
		return nil
	}
	numAlign := ver/7 + 2
	step := 0
	if ver == 32 {
		step = 26
	} else {
		step = ((ver*4 + numAlign*2 + 1) / (numAlign*2 - 2)) * 2
	}
	result := make([]int, numAlign)
	result[0] = 6
	for i, pos := numAlign-1, ver*4+10; i >= 1; i, pos = i-1, pos-step {
		result[i] = pos
	}
	return result
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func drawFunctionPatterns(m, fn []bool, version int) {
	size := version*4 + 17

	// Finder patterns and their white separators.
	for _, corner := range [][2]int{{0, 0}, {size - 8, 0}, {0, size - 8}} {
		for dy := 0; dy < 8; dy++ {
			for dx := 0; dx < 8; dx++ {
				setFunction(m, fn, size, corner[0]+dx, corner[1]+dy, false)
			}
		}
	}
	for _, center := range [][2]int{{3, 3}, {size - 4, 3}, {3, size - 4}} {
		for dy := -3; dy <= 3; dy++ {
			for dx := -3; dx <= 3; dx++ {
				d := abs(dx)
				if abs(dy) > d {
					d = abs(dy)
				}
				setFunction(m, fn, size, center[0]+dx, center[1]+dy, d != 2)
			}
		}
	}

	// Timing patterns.
	for i := 8; i < size-8; i++ {
		setFunction(m, fn, size, i, 6, i%2 == 0)
		setFunction(m, fn, size, 6, i, i%2 == 0)
	}

	// Alignment patterns.
	pos := alignmentPositions(version)
	last := len(pos) - 1
	for i := 0; i < len(pos); i++ {
		for j := 0; j < len(pos); j++ {
			if (i == 0 && j == 0) || (i == 0 && j == last) || (i == last && j == 0) {
				continue
			}
			cx, cy := pos[j], pos[i]
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					d := abs(dx)
					if abs(dy) > d {
						d = abs(dy)
					}
					setFunction(m, fn, size, cx+dx, cy+dy, d != 1)
				}
			}
		}
	}

	// Version information (versions 7 and up).
	if version >= 7 {
		rem := version
		for i := 0; i < 12; i++ {
			rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
		}
		bits := version<<12 | rem
		for i := 0; i < 18; i++ {
			bit := (bits>>uint(i))&1 != 0
			a := size - 11 + i%3
			b := i / 3
			setFunction(m, fn, size, a, b, bit)
			setFunction(m, fn, size, b, a, bit)
		}
	}
}

func markFormatCells(fn []bool, size int) {
	mark := func(x, y int) {
		if x < 0 || y < 0 || x >= size || y >= size {
			return
		}
		fn[y*size+x] = true
	}
	for i := 0; i <= 5; i++ {
		mark(8, i)
	}
	mark(8, 7)
	mark(8, 8)
	mark(7, 8)
	for i := 9; i < 15; i++ {
		mark(14-i, 8)
	}
	for i := 0; i < 8; i++ {
		mark(size-1-i, 8)
	}
	for i := 8; i < 15; i++ {
		mark(8, size-15+i)
	}
	// Dark module.
	mark(8, size-8)
}

func drawCodewords(m, fn []bool, size int, data []byte) {
	bitIndex := 0
	totalBits := len(data) * 8
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				upward := ((right + 1) & 2) == 0
				y := vert
				if upward {
					y = size - 1 - vert
				}
				if fn[y*size+x] {
					continue
				}
				dark := false
				if bitIndex < totalBits {
					dark = (data[bitIndex>>3]>>uint(7-(bitIndex&7)))&1 != 0
					bitIndex++
				}
				m[y*size+x] = dark
			}
		}
	}
}

func maskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	case 7:
		return ((x+y)%2+x*y%3)%2 == 0
	default:
		return false
	}
}

func applyMask(m, fn []bool, size, mask int) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if !fn[y*size+x] && maskBit(mask, x, y) {
				m[y*size+x] = !m[y*size+x]
			}
		}
	}
}

func drawFormatBits(m []bool, size, mask int) {
	// Error correction level M has format bits 0.
	data := mask // (0 << 3) | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412
	bit := func(i int) bool { return (bits>>uint(i))&1 != 0 }
	set := func(x, y int, dark bool) { setModule(m, size, x, y, dark) }

	for i := 0; i <= 5; i++ {
		set(8, i, bit(i))
	}
	set(8, 7, bit(6))
	set(8, 8, bit(7))
	set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		set(size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		set(8, size-15+i, bit(i))
	}
	set(8, size-8, true)
}

const (
	penaltyN1 = 3
	penaltyN2 = 3
	penaltyN3 = 40
	penaltyN4 = 10
)

func penaltyScore(m []bool, size int) int {
	n1, n2, n3, n4 := penaltyParts(m, size)
	return n1 + n2 + n3 + n4
}

func penaltyParts(m []bool, size int) (p1, p2, p3, p4 int) {
	for y := 0; y < size; y++ {
		runColor := false
		runX := 0
		var runHistory [7]int
		for x := 0; x < size; x++ {
			color := m[y*size+x]
			if color == runColor {
				runX++
				if runX == 5 {
					p1 += penaltyN1
				} else if runX > 5 {
					p1++
				}
			} else {
				finderPenaltyAddHistory(runX, &runHistory, size)
				if !runColor {
					p3 += finderPenaltyCountPatterns(&runHistory) * penaltyN3
				}
				runColor = color
				runX = 1
			}
		}
		p3 += finderPenaltyTerminateAndCount(runColor, runX, &runHistory, size) * penaltyN3
	}
	for x := 0; x < size; x++ {
		runColor := false
		runY := 0
		var runHistory [7]int
		for y := 0; y < size; y++ {
			color := m[y*size+x]
			if color == runColor {
				runY++
				if runY == 5 {
					p1 += penaltyN1
				} else if runY > 5 {
					p1++
				}
			} else {
				finderPenaltyAddHistory(runY, &runHistory, size)
				if !runColor {
					p3 += finderPenaltyCountPatterns(&runHistory) * penaltyN3
				}
				runColor = color
				runY = 1
			}
		}
		p3 += finderPenaltyTerminateAndCount(runColor, runY, &runHistory, size) * penaltyN3
	}
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			color := m[y*size+x]
			if color == m[y*size+x+1] && color == m[(y+1)*size+x] && color == m[(y+1)*size+x+1] {
				p2 += penaltyN2
			}
		}
	}
	dark := 0
	for _, v := range m {
		if v {
			dark++
		}
	}
	total := size * size
	// Standard penalty 4: 10 points for every full 5% the dark ratio deviates
	// from 50%.
	k := abs(dark*20-total*10) / total
	p4 = k * penaltyN4
	return p1, p2, p3, p4
}

func finderPenaltyCountPatterns(runHistory *[7]int) int {
	n := runHistory[1]
	core := n > 0 && runHistory[2] == n && runHistory[3] == n*3 && runHistory[4] == n && runHistory[5] == n
	result := 0
	if core && runHistory[0] >= n*4 && runHistory[6] >= n {
		result++
	}
	if core && runHistory[6] >= n*4 && runHistory[0] >= n {
		result++
	}
	return result
}

func finderPenaltyTerminateAndCount(currentRunColor bool, currentRunLength int, runHistory *[7]int, size int) int {
	if currentRunColor {
		finderPenaltyAddHistory(currentRunLength, runHistory, size)
		currentRunLength = 0
	}
	currentRunLength += size
	finderPenaltyAddHistory(currentRunLength, runHistory, size)
	return finderPenaltyCountPatterns(runHistory)
}

func finderPenaltyAddHistory(currentRunLength int, runHistory *[7]int, size int) {
	if runHistory[0] == 0 {
		currentRunLength += size
	}
	copy(runHistory[1:], runHistory[0:len(runHistory)-1])
	runHistory[0] = currentRunLength
}
