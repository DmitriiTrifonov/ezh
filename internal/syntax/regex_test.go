package syntax

import (
	"fmt"
	"strings"
	"testing"
)

func show(line string, spans []Span) string {
	names := map[Kind]string{Comment: "c", String: "s", Number: "n", Keyword: "k", Type: "t", Constant: "C", Function: "f"}
	var b strings.Builder
	for _, sp := range spans {
		fmt.Fprintf(&b, "%s:%q ", names[sp.Kind], line[sp.Start:sp.End])
	}
	return strings.TrimSpace(b.String())
}

func TestGo(t *testing.T) {
	g := ForPath("x/main.go")
	for line, want := range map[string]string{
		`func main() { return 42 }`:   `k:"func" f:"main" k:"return" n:"42"`,
		`s := "a // not a comment"`:   `s:"\"a // not a comment\""`,
		`x := nil // real comment`:    `C:"nil" c:"// real comment"`,
		`var r rune = '\''`:           `k:"var" t:"rune" s:"'\\''"`,
		"q := `raw` + \"unterminated": "s:\"`raw`\" s:\"\\\"unterminated\"",
		`/* a */ x /* b`:              `c:"/* a */" c:"/* b"`,
		`format(0x1F, 1.5e3)`:         `f:"format" n:"0x1F" n:"1.5e3"`,
	} {
		if got := show(line, g.Line([]byte(line))); got != want {
			t.Errorf("%s\n got %s\nwant %s", line, got, want)
		}
	}
}

func TestLinkerScript(t *testing.T) {
	g := ForPath("stm32.ld")
	for line, want := range map[string]string{
		`/* STM32 linker script */`:                       `c:"/* STM32 linker script */"`,
		`ENTRY(Reset_Handler)`:                            `k:"ENTRY"`,
		`FLASH (rx) : ORIGIN = 0x08000000, LENGTH = 512K`: `k:"ORIGIN" n:"0x08000000" k:"LENGTH" n:"512K"`,
		`RAM(rwx) : org = 0x20000000, len = 128K`:         `k:"org" n:"0x20000000" k:"len" n:"128K"`,
		`_estack = ORIGIN(RAM) + LENGTH(RAM);`:            `f:"ORIGIN" f:"LENGTH"`,
		`.text : { KEEP(*(.isr_vector)) *(.text.*) }`:     `t:".text" f:"KEEP" t:".isr_vector" t:".text"`,
		`.bss (NOLOAD) : { *(COMMON) } > RAM`:             `t:".bss" t:"NOLOAD" k:"COMMON"`,
		`crt0.o(.text) libgcc.a(.rodata.str1.1)`:          `t:".text" t:".rodata.str1.1"`,
		`. = ALIGN(4); PROVIDE(_etext = .);`:              `f:"ALIGN" n:"4" f:"PROVIDE"`,
		`/DISCARD/ : { *(.comment) }`:                     `C:"/DISCARD/" t:".comment"`,
		`text PT_LOAD FILEHDR PHDRS ;`:                    `C:"PT_LOAD" k:"FILEHDR" k:"PHDRS"`,
		`ASSERT(_end <= _stack, "RAM overflow")`:          `k:"ASSERT" s:"\"RAM overflow\""`,
		`x = 128M + 1G + 0b1010 + 0755 + 0FFh + 0;`:       `n:"128M" n:"1G" n:"0b1010" n:"0755" n:"0FFh" n:"0"`,
	} {
		if got := show(line, g.Line([]byte(line))); got != want {
			t.Errorf("%s\n got %s\nwant %s", line, got, want)
		}
	}
}

func TestForPath(t *testing.T) {
	for path, want := range map[string]string{
		"a.go": "go", "Makefile": "script", "x.RS": "c-like", "README.md": "markdown", "init.lua": "lua",
		"app.ld": "ld", "vmlinux.lds": "ld", "boot.ldscript": "ld", "rom.linkerscript": "ld", "memory.x": "ld", "BOARD.LD": "ld",
	} {
		if l := ForPath(path); l == nil || l.Name != want {
			t.Errorf("%s: %v", path, l)
		}
	}
	for _, path := range []string{"app.ld", "vmlinux.lds", "boot.ldscript", "rom.linkerscript", "memory.x"} {
		if got := GrammarForPath(path); got != "linkerscript" {
			t.Errorf("GrammarForPath(%q) = %q, want linkerscript", path, got)
		}
	}
	if ForPath("notes.txt") != nil {
		t.Error("txt highlighted")
	}
	if ForPath("notes.txt").Line([]byte("x")) != nil {
		t.Error("nil lang returned spans")
	}
}

func TestCacheNoAlloc(t *testing.T) {
	g := ForPath("a.go")
	line := []byte("func f() {}")
	g.Line(line)
	if n := testing.AllocsPerRun(100, func() { g.Line(line) }); n != 0 {
		t.Errorf("%v allocs per cached line", n)
	}
}
