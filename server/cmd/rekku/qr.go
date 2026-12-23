package main

import (
	"fmt"
	"strings"

	"rsc.io/qr"
)

const (
	qrQuietZone = 2 // modules of white around the code
	// Colours 16 and 231 of the 256-colour palette are pure black and pure
	// white. Terminal themes change colours 0 to 15, but rarely these.
	qrBlack = 16
	qrWhite = 231
)

// renderQR draws the code with the upper half block: each character shows
// two modules, the upper one in the foreground colour and the lower one in
// the background colour. Every character sets both colours, so the code
// scans on a dark and on a light theme.
func renderQR(code *qr.Code) string {
	colour := func(x, y int) int {
		if code.Black(x, y) {
			return qrBlack
		}
		return qrWhite
	}
	var b strings.Builder
	end := code.Size + qrQuietZone
	for y := -qrQuietZone; y < end; y += 2 {
		for x := -qrQuietZone; x < end; x++ {
			// Black reports false outside the code, so the quiet zone and
			// a last odd row are white.
			fmt.Fprintf(&b, "\x1b[38;5;%d;48;5;%dm▀", colour(x, y), colour(x, y+1))
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}
