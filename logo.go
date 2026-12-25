package main

import (
	"fmt"
	"os"
	"strings"
)

const logo = `██████╗ ██████╗ ███╗   ███╗
██╔══██╗██╔══██╗████╗ ████║
██████╔╝██████╔╝██╔████╔██║
██╔═══╝ ██╔═══╝ ██║╚██╔╝██║
██║     ██║     ██║ ╚═╝ ██║
╚═╝     ╚═╝     ╚═╝     ╚═╝`

// One 256-colour code per line of the logo: a grass block, with dirt below.
var logoColors = []int{120, 77, 70, 137, 130, 94}

// banner returns the logo and version. When the output isn't a terminal, it is
// only the version, so scripts can read it.
func banner() string {
	if !isTerminal(os.Stdout) {
		return "ppm " + version + "\n"
	}
	var b strings.Builder
	b.WriteString("\n")
	for i, line := range strings.Split(logo, "\n") {
		b.WriteString("  " + paint(line, logoColors[i]) + "\n")
	}
	fmt.Fprintf(&b, "\n  %s  Plugins for Paper and Spigot, neatly stacked.\n\n", paint("v"+version, 77))
	return b.String()
}

// paint colours text, unless the user has turned colours off (no-color.org).
func paint(text string, color int) string {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return text
	}
	return fmt.Sprintf("\x1b[38;5;%dm%s\x1b[0m", color, text)
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
