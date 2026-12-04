// Command mkico packs PNGs into a Windows .ico (each image stored as PNG,
// which Windows Vista and later read).
//
//	go run ./tools/mkico OUT.ico IN.png...
package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"log"
	"os"
)

func main() {
	if len(os.Args) < 3 {
		log.Fatal("usage: mkico OUT.ico IN.png...")
	}
	ins := os.Args[2:]
	var dir, data bytes.Buffer
	binary.Write(&dir, binary.LittleEndian, [3]uint16{0, 1, uint16(len(ins))})
	offset := 6 + 16*len(ins)
	for _, in := range ins {
		b, err := os.ReadFile(in)
		if err != nil {
			log.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			log.Fatalf("%s: %v", in, err)
		}
		dim := func(n int) byte { // 256 is written as 0
			if n >= 256 {
				return 0
			}
			return byte(n)
		}
		dir.Write([]byte{dim(cfg.Width), dim(cfg.Height), 0, 0})
		binary.Write(&dir, binary.LittleEndian, struct {
			Planes, Bits uint16
			Size, Offset uint32
		}{1, 32, uint32(len(b)), uint32(offset + data.Len())})
		data.Write(b)
	}
	if err := os.WriteFile(os.Args[1], append(dir.Bytes(), data.Bytes()...), 0o644); err != nil {
		log.Fatal(err)
	}
}
