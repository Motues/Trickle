package qrcode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

// Reference matrices were generated with libqrencode 4.x
// (QRcode_encodeString8bit, version auto, level M). The encoder must match the
// reference matrix when forced to the same mask; auto mask selection may pick
// a different but equally valid mask.
func TestEncodeMatchesReferenceMask(t *testing.T) {
	cases := []struct {
		name string
		text string
		ver  int
		mask int
		want string
	}{
		{
			name: "version 1",
			text: "hello",
			ver:  1,
			mask: 7,
			want: "46b1b5d5f4c51e603f46b13f6014781b41056012dcb3a268c0e391e07f963f3c",
		},
		{
			name: "typical otpauth",
			text: "otpauth://totp/Trickle:admin?secret=JBSWY3DPEHPK3PXP&issuer=Trickle",
			ver:  5,
			mask: 4,
			want: "ba9bf9dea1afd023b8cc2b0eb320ee00e86115ab912030b3785edcef146a5d6f",
		},
		{
			name: "full otpauth",
			text: "otpauth://totp/Trickle:admin?secret=" + strings.Repeat("A", 32) + "&issuer=Trickle&algorithm=SHA1&digits=6&period=30",
			ver:  7,
			mask: 3,
			want: "55a85ecc070f0df58f448c6e344493437d7ddeab626e192a2e589ad4fda3f5c9",
		},
		{
			name: "long account",
			text: "otpauth://totp/Trickle:user_name-0123456789-abcdefghijklmnopqrstuvwxyz-ABCDEFGHIJKLMNOPQRSTUVWXYZ?secret=" + strings.Repeat("B", 32) + "&issuer=Trickle",
			ver:  8,
			mask: 2,
			want: "cae247b6c8c48b69053670d12035a5884f80f67ca05cc7926debb58cdd8a93f9",
		},
		{
			name: "utf8 account",
			text: "otpauth://totp/Trickle:" + strings.Repeat("测试用户", 8) + "?secret=" + strings.Repeat("C", 32) + "&issuer=Trickle",
			ver:  9,
			mask: 1,
			want: "cd242f260aadc56ee5451d02aa78fdb50d02b5f831497a21b2504d7926af2eb3",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, err := encodeBytes([]byte(tc.text), tc.mask)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if code.Version != tc.ver {
				t.Fatalf("version = %d, want %d", code.Version, tc.ver)
			}
			if got := matrixHash(code); got != tc.want {
				t.Fatalf("matrix hash = %s, want %s\n%s", got, tc.want, render(code))
			}

			auto, err := Encode(tc.text)
			if err != nil {
				t.Fatalf("Encode auto: %v", err)
			}
			if auto.Version != tc.ver {
				t.Fatalf("auto version = %d, want %d", auto.Version, tc.ver)
			}
			if got := matrixHash(auto); got != matrixHash(mustEncodeMask(t, tc.text, auto.Mask)) {
				t.Fatal("auto matrix does not match a forced-mask encode")
			}
			if got := formatMask(t, auto); got != auto.Mask {
				t.Fatalf("format bits encode mask %d, want %d", got, auto.Mask)
			}
		})
	}
}

func mustEncodeMask(t *testing.T, text string, mask int) *Code {
	t.Helper()
	c, err := encodeBytes([]byte(text), mask)
	if err != nil {
		t.Fatalf("encodeBytes(mask=%d): %v", mask, err)
	}
	return c
}

func render(c *Code) string {
	var rows []string
	for y := 0; y < c.Size; y++ {
		var b strings.Builder
		for x := 0; x < c.Size; x++ {
			if c.Dark(x, y) {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		rows = append(rows, b.String())
	}
	return strings.Join(rows, "\n")
}

func matrixHash(c *Code) string {
	sum := sha256.Sum256([]byte(render(c)))
	return hex.EncodeToString(sum[:])
}

func formatMask(t *testing.T, c *Code) int {
	t.Helper()
	bit := func(x, y int) int {
		if c.Dark(x, y) {
			return 1
		}
		return 0
	}
	var val int
	pos := 0
	for i := 0; i <= 5; i++ {
		val |= bit(8, i) << uint(pos)
		pos++
	}
	val |= bit(8, 7) << 6
	val |= bit(8, 8) << 7
	val |= bit(7, 8) << 8
	for i := 9; i < 15; i++ {
		val |= bit(14-i, 8) << uint(i)
	}
	unmasked := val ^ 0x5412
	if got := (unmasked >> 13) & 3; got != 0 {
		t.Fatalf("format bits encode error correction level %d, want M (0)", got)
	}
	if fmt.Sprint((unmasked>>10)&7) == "" {
		t.Fatal("unreachable")
	}
	return (unmasked >> 10) & 7
}

func TestEncodeTooLong(t *testing.T) {
	if _, err := Encode(strings.Repeat("x", 1000)); err == nil {
		t.Fatal("Encode accepted data beyond version 15 capacity")
	}
}

func TestSVG(t *testing.T) {
	code, err := Encode("hello")
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	data, err := code.SVG(4)
	if err != nil {
		t.Fatalf("SVG: %v", err)
	}
	if !strings.HasPrefix(data, "<svg ") || !strings.HasSuffix(data, "</svg>") {
		t.Fatal("SVG output is not a complete svg element")
	}
}
