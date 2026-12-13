package infocard

import "image/color"

// Palette colors a card. Neutrals carry the look: deep grays, white for
// the brightest text, and one warm accent used sparingly (the eyebrow and
// section labels). Status colors (info, error) are termetry's fixed ones.
type Palette struct {
	Card, Tile, Line, Edge  color.RGBA
	Bright, Body, Dim       color.RGBA
	Accent                  color.RGBA
	CapBg, CapEdge, CapText color.RGBA
	CapLow                  color.RGBA // the key's lip, under it
	Pill                    color.RGBA // a gesture's outline
	Info, Error             color.RGBA
}

func (p Palette) color(r role) color.RGBA {
	switch r {
	case rCard:
		return p.Card
	case rTile:
		return p.Tile
	case rLine:
		return p.Line
	case rBright:
		return p.Bright
	case rBody:
		return p.Body
	case rDim:
		return p.Dim
	case rAccent:
		return p.Accent
	case rCapBg:
		return p.CapBg
	case rCapEdge:
		return p.CapEdge
	case rCapText:
		return p.CapText
	case rCapLow:
		return p.CapLow
	case rPill:
		return p.Pill
	case rInfo:
		return p.Info
	case rError:
		return p.Error
	}
	return p.Body
}

func hex(v uint32) color.RGBA { return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255} }

// Cinder is the cards' palette: deep grays, white for the brightest
// text and one warm orange accent.
var Cinder = Palette{
	Card: hex(0x181b1f), Tile: hex(0x202328), Line: hex(0x2c3036), Edge: hex(0x383c44),
	Bright: hex(0xffffff), Body: hex(0xccccdc), Dim: hex(0x8e8e9e), Accent: hex(0xff8833),
	CapBg: hex(0x272a30), CapEdge: hex(0x41454d), CapText: hex(0xffffff), CapLow: hex(0x0b0c0e), Pill: hex(0x50545d),
	Info: hex(0x22c3ee), Error: hex(0xff3b4f),
}
