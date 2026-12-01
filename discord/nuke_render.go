package discord

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"math"
	"math/rand/v2"
	"strings"
	"unicode"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	nukeWidth  = 640
	nukeHeight = 360
	nukeFrames = 64
	nukeImpact = 22
)

const (
	nukeInk uint8 = iota
	nukeSky
	nukeGround
	nukeGreen
	nukeYellow
	nukeOrange
	nukeRed
	nukeBlood
	nukeSmoke
	nukeAsh
	nukeWhite
	nukeDarkBlood
	nukeWetBlood
	nukeDarkSmoke
	nukeDust
	nukeSteel
	nukeEmber
	// Each sky ramp is six consecutive entries, zenith first.
	nukeSkyCool
	nukeSkyWarm = nukeSkyCool + 6
	nukeSkyAsh  = nukeSkyWarm + 6
)

var nukePalette = append(color.Palette{
	color.RGBA{22, 23, 22, 255}, color.RGBA{144, 150, 143, 255},
	color.RGBA{91, 86, 70, 255}, color.RGBA{57, 70, 49, 255},
	color.RGBA{255, 211, 85, 255}, color.RGBA{243, 113, 24, 255},
	color.RGBA{183, 45, 21, 255}, color.RGBA{128, 10, 16, 255},
	color.RGBA{66, 64, 61, 255}, color.RGBA{116, 109, 95, 255},
	color.RGBA{255, 245, 209, 255}, color.RGBA{57, 5, 10, 255},
	color.RGBA{190, 26, 30, 255}, color.RGBA{38, 37, 36, 255},
	color.RGBA{157, 139, 106, 255}, color.RGBA{110, 118, 107, 255},
	color.RGBA{140, 50, 24, 255},
	color.RGBA{58, 72, 92, 255}, color.RGBA{78, 94, 112, 255}, color.RGBA{101, 116, 129, 255},
	color.RGBA{126, 138, 144, 255}, color.RGBA{152, 158, 154, 255}, color.RGBA{178, 174, 160, 255},
	color.RGBA{74, 20, 22, 255}, color.RGBA{120, 35, 25, 255}, color.RGBA{165, 60, 30, 255},
	color.RGBA{205, 95, 40, 255}, color.RGBA{236, 140, 60, 255}, color.RGBA{252, 190, 100, 255},
	color.RGBA{40, 38, 40, 255}, color.RGBA{56, 52, 52, 255}, color.RGBA{74, 68, 64, 255},
	color.RGBA{95, 86, 76, 255}, color.RGBA{120, 106, 88, 255}, color.RGBA{146, 124, 96, 255},
}, palette.WebSafe...)

var nukeBayer = [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}

func renderNukeGIF(name string, avatar image.Image) ([]byte, error) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > 42 {
		name = string(runes[:39]) + "..."
	}
	if name == "" {
		name = "TARGET"
	}

	head := image.NewPaletted(image.Rect(0, 0, 84, 84), nukePalette)
	if avatar != nil && !avatar.Bounds().Empty() {
		scaled := image.NewRGBA(head.Bounds())
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), avatar, avatar.Bounds(), draw.Src, nil)
		draw.FloydSteinberg.Draw(head, head.Bounds(), scaled, image.Point{})
	} else {
		nukeRect(head, head.Bounds(), nukeAsh)
		nukeEllipse(head, 29, 34, 4, 5, nukeInk)
		nukeEllipse(head, 55, 34, 4, 5, nukeInk)
		nukeRect(head, image.Rect(28, 57, 57, 61), nukeInk)
	}

	animation := &gif.GIF{LoopCount: 0}
	for frame := range nukeFrames {
		t := frame - nukeImpact
		scene := image.NewPaletted(image.Rect(0, 0, nukeWidth, nukeHeight), nukePalette)
		// The sky warms upward from the horizon at impact, then smoke darkens it from the top down.
		for y := 30; y < 299; y++ {
			ramp := nukeSkyCool
			if t >= 0 && y > 299-(t+1)*30 {
				ramp = nukeSkyWarm
			}
			if t > 14+(y-30)/25 {
				ramp = nukeSkyAsh
			}
			level := (y - 30) * 5 * 16 / 269
			for x := range nukeWidth {
				shade := level / 16
				if level%16 > nukeBayer[y%4][x%4] {
					shade++
				}
				scene.Pix[scene.PixOffset(x, y)] = ramp + uint8(min(shade, 5))
			}
		}
		// Distant silhouettes give the blast a scale reference and turn black against the fireball.
		skyline := uint8(nukeSkyCool + 1)
		if t >= 0 {
			skyline = nukeInk
		}
		for building := range 19 {
			x, height := building*37-12, 12+(building*23)%49
			nukeRect(scene, image.Rect(x, 293-height, x+25, 299), skyline)
			if t < 0 {
				for window := 0; window < height-8; window += 9 {
					nukeRect(scene, image.Rect(x+5, 299-height+window, x+9, 302-height+window), nukeSkyCool+4)
				}
			}
		}
		nukeRect(scene, image.Rect(0, 299, nukeWidth, nukeHeight), nukeGround)
		for stone := range 90 {
			x, y := (stone*173)%nukeWidth, 301+(stone*37)%28
			nukeRect(scene, image.Rect(x, y, x+2+stone%3, y+1), nukeAsh)
		}
		// Reset the seed per frame so every fragment follows one stable trajectory.
		rng := rand.New(rand.NewPCG(17, 93))
		label, labelInk, labelBox := "TARGET ACQUIRED", nukeYellow, nukeInk
		if t < 0 {
			nukeEllipse(scene, 320, 303, 47, 8, nukeInk)
			nukeLine(scene, 310, 273, 300, 301, 7, nukeInk)
			nukeLine(scene, 330, 273, 341, 301, 7, nukeInk)
			nukeLine(scene, 306, 241, 286, 268, 7, nukeGreen)
			nukeLine(scene, 334, 241, 354, 268, 7, nukeGreen)
			nukeEllipse(scene, 320, 253, 20, 31, nukeInk)
			nukeEllipse(scene, 322, 251, 16, 27, nukeGreen)
			nukeRect(scene, image.Rect(277, 149, 363, 235), nukeInk)
			draw.Draw(scene, image.Rect(278, 150, 362, 234), head, image.Point{}, draw.Src)
			// Lock-on brackets tighten as the bomb closes in.
			if frame%4 < 3 {
				pad := max(4, 18-frame*2/3)
				for _, corner := range [4][2]int{{-1, -1}, {1, -1}, {-1, 1}, {1, 1}} {
					cx, cy := 320+corner[0]*(42+pad), 192+corner[1]*(42+pad)
					nukeLine(scene, cx, cy, cx-corner[0]*16, cy, 1, nukeRed)
					nukeLine(scene, cx, cy, cx, cy-corner[1]*16, 1, nukeRed)
				}
			}
			if frame >= 6 {
				fall := frame - 6
				y := -60 + fall*fall*4/5
				for streak := range 4 {
					x := 304 + streak*11
					nukeLine(scene, x, y-96+streak%2*14, x, y-46, 0, nukeSkyCool+5)
				}
				nukeLine(scene, 302, y-40, 290, y-62, 4, nukeInk)
				nukeLine(scene, 338, y-40, 350, y-62, 4, nukeInk)
				nukeLine(scene, 320, y-38, 320, y-66, 4, nukeInk)
				nukeLine(scene, 303, y-42, 293, y-59, 2, nukeSteel)
				nukeLine(scene, 337, y-42, 347, y-59, 2, nukeSteel)
				nukeEllipse(scene, 320, y, 21, 42, nukeInk)
				nukeEllipse(scene, 320, y-1, 18, 39, nukeSteel)
				nukeEllipse(scene, 313, y-6, 6, 28, nukeSkyCool+5)
				nukeRect(scene, image.Rect(303, y-16, 338, y-8), nukeYellow)
				nukeRect(scene, image.Rect(303, y-16, 338, y-14), nukeInk)
				nukeEllipse(scene, 320, y+26, 9, 12, nukeInk)
				nukeEllipse(scene, 318, y+24, 3, 5, nukeSmoke)
			}
		} else {
			label, labelInk, labelBox = "DIRECT HIT", nukeWhite, nukeRed
			if t == 0 {
				nukeRect(scene, scene.Bounds(), nukeWhite)
			} else if t == 1 {
				// A one-frame negative burns the skyline and target outline into the flash.
				nukeRect(scene, scene.Bounds(), nukeYellow)
				for building := range 19 {
					x, height := building*37-12, 12+(building*23)%49
					nukeRect(scene, image.Rect(x, 293-height, x+25, 299), nukeOrange)
				}
				nukeRect(scene, image.Rect(0, 299, nukeWidth, nukeHeight), nukeOrange)
				nukeRect(scene, image.Rect(277, 149, 363, 235), nukeInk)
				nukeEllipse(scene, 320, 253, 20, 31, nukeInk)
				nukeLine(scene, 310, 273, 300, 301, 7, nukeInk)
				nukeLine(scene, 330, 273, 341, 301, 7, nukeInk)
			} else {
				if t < 22 {
					nukeEllipse(scene, 320, 301, 260-t*10, 5, nukeEmber)
				}
				// A ground-hugging shock front outruns the rising fireball.
				ring := min(430, t*20)
				nukeEllipse(scene, 320, 302, ring, 7+t/2, nukeDust)
				nukeEllipse(scene, 320, 302, max(1, ring-18), max(1, t/2), nukeGround)
				nukeEllipse(scene, 320, 304, 50+min(t*3, 85), 14, nukeInk)
				nukeEllipse(scene, 320, 305, 36+min(t*2, 69), 8, nukeDarkBlood)
				for debris := range 44 {
					angle := rng.Float64() * 2 * math.Pi
					speed := float64(4 + rng.IntN(10))
					x := 320 + int(math.Cos(angle)*speed*float64(t))
					y := min(302+debris%20, 242-int(math.Abs(math.Sin(angle))*speed*float64(t))+t*t/2)
					nukeEllipse(scene, x, y, 2+debris%4, 1+debris%3, nukeInk)
					if debris%3 == 0 && t < 23 {
						nukeEllipse(scene, x-1, y-1, 1, 1, nukeOrange)
					}
				}
				rise := min(t, 34)
				cloudY := 274 - rise*4
				// Tapered stem with a lit left edge and a core that cools from fire to smoke.
				core := nukeOrange
				if t > 14 {
					core = nukeEmber
				}
				if t > 30 {
					core = nukeDarkSmoke
				}
				// Separate passes keep each layer continuous instead of banding.
				for pass := range 3 {
					for y := 300; y >= cloudY+8; y -= 3 {
						along := float64(300-y) / float64(max(1, 292-cloudY))
						width := 9 + rise/3 + int((1-along)*(1-along)*26)
						x := 320 + int(math.Sin(float64(y)*0.09+float64(t)*0.4)*3*along)
						switch pass {
						case 0:
							nukeEllipse(scene, x, y, width+3, 5, nukeDarkSmoke)
						case 1:
							nukeEllipse(scene, x-width/2, y, width/3, 4, nukeSmoke)
						default:
							nukeEllipse(scene, x+2, y, max(1, width/3), 4, core)
						}
					}
				}
				// Condensation collar around the stem once it has climbed.
				if t > 10 {
					collarY, collar := 300-(300-cloudY)*2/5, 16+min(t-10, 18)*3
					nukeEllipse(scene, 320, collarY+3, collar+10, 4+collar/6, nukeDarkSmoke)
					nukeEllipse(scene, 317, collarY, collar+4, 2+collar/7, nukeSmoke)
					nukeEllipse(scene, 312, collarY-2, collar*2/3, 1+collar/12, nukeAsh)
				}
				// Uneven lobes over a glowing underside avoid a flat mushroom outline.
				underside := nukeOrange
				if t > 16 {
					underside = nukeRed
				}
				if t > 26 {
					underside = nukeEmber
				}
				nukeEllipse(scene, 320, cloudY+14+rise/4, 20+rise*4, 8+rise/3, underside)
				for puff := range 24 {
					angle := rng.Float64() * 2 * math.Pi
					x := 320 + int(math.Cos(angle)*float64(18+rise*4)*(0.5+rng.Float64()/2))
					y := cloudY + int(math.Sin(angle)*float64(8+rise/2)) + rng.IntN(15) - 7
					radius := 13 + rise/2 + rng.IntN(10)
					outer, inner, light := nukeRed, nukeOrange, nukeYellow
					if t > 16+puff%8 {
						outer, inner, light = nukeDarkSmoke, nukeSmoke, nukeAsh
						if y > cloudY && t < 34 {
							outer = nukeEmber
						}
					}
					nukeEllipse(scene, x, y+7, radius+6, radius, outer)
					nukeEllipse(scene, x-3, y-3, radius, radius-3, inner)
					nukeEllipse(scene, x-6, y-7, radius/2, radius/3, light)
				}
				if t < 25 {
					radius := 25 + min(t*5, 72)
					nukeEllipse(scene, 320, 266-t*2, radius, radius*3/4, nukeRed)
					nukeEllipse(scene, 315, 260-t*2, radius*4/5, radius*3/5, nukeOrange)
					nukeEllipse(scene, 311, 254-t*2, radius/2, radius*2/5, nukeYellow)
					nukeEllipse(scene, 307, 249-t*2, radius/4, radius/4, nukeWhite)
					fire := rand.New(rand.NewPCG(71, 22))
					for flame := 0; flame < 30; flame++ {
						angle, reach := fire.Float64()*2*math.Pi, fire.Float64()
						x := 315 + int(math.Cos(angle)*float64(radius)*reach)
						y := 260 - t*2 + int(math.Sin(angle)*float64(radius)*reach*0.7)
						ink := nukeOrange
						if reach < 0.6 {
							ink = nukeYellow
						}
						if reach < 0.25 {
							ink = nukeWhite
						}
						nukeEllipse(scene, x, y, 6+fire.IntN(13), 4+fire.IntN(10), ink)
					}
				}
				// Avatar fragments and ballistic spray keep the effect tied to this target.
				for piece := range 36 {
					vx, vy := rng.IntN(29)-14, 6+rng.IntN(12)
					x := 320 + vx*t
					y := min(309+piece%15, 209-vy*t+t*t/2)
					previousY := min(309+piece%15, 209-vy*(t-1)+(t-1)*(t-1)/2)
					nukeLine(scene, x-vx, previousY, x, y, 1+piece%3, nukeDarkBlood)
					nukeEllipse(scene, x, y, 3+piece%5, 2+piece%3, nukeBlood)
					if t < 15 && piece%4 == 0 {
						source := image.Pt(piece%6*14, piece/6*14)
						draw.Draw(scene, image.Rect(x-4, y-4, x+4, y+4), head, source, draw.Src)
					}
					if y >= 309 {
						nukeEllipse(scene, x, y, 5+piece%7, 2, nukeWetBlood)
					}
				}
				// Lens splatter lands one hit at a time, streaks away from the blast, then drips.
				for splash := range 11 {
					x, y, radius := rng.IntN(nukeWidth), 65+rng.IntN(230), 6+rng.IntN(11)
					if t < 4+splash {
						continue
					}
					dx, dy := float64(x-320), float64(y-250)
					length := math.Max(1, math.Hypot(dx, dy))
					dx, dy = dx/length, dy/length
					for step := range 6 {
						along := float64(radius) * (0.8 + float64(step)*0.45)
						nukeEllipse(scene, x+int(dx*along), y+int(dy*along), max(1, radius*(6-step)/9), max(1, radius*(6-step)/10), nukeDarkBlood)
					}
					for drop := range 4 {
						along := float64(radius) * (3.6 + float64(drop)*0.9)
						side := float64(drop%2*2-1) * float64(radius) * 0.4
						nukeEllipse(scene, x+int(dx*along-dy*side), y+int(dy*along+dx*side), 1+(drop+splash)%3, 1+(drop+splash)%2, nukeBlood)
					}
					nukeEllipse(scene, x, y, radius+2, radius+1, nukeDarkBlood)
					nukeEllipse(scene, x-1, y-1, radius, radius-1, nukeBlood)
					nukeEllipse(scene, x-radius/3, y-radius/3, max(1, radius/4), max(1, radius/5), nukeWetBlood)
					drip := min(326-y, (t-4-splash)*(3+splash%3)/2)
					nukeLine(scene, x+radius/3, y, x+radius/3, y+radius+drip, 1+splash%2, nukeBlood)
					nukeEllipse(scene, x+radius/3, y+radius+drip, 2+splash%2, 3, nukeDarkBlood)
				}
			}
			if t > 27 {
				label, labelInk, labelBox = "TARGET VAPORIZED", nukeInk, nukeYellow
			}
		}
		canvas := scene
		// Shake decays over the first frames after the flash.
		if t >= 2 && t < 12 {
			amp := float64(12 - t)
			canvas = image.NewPaletted(scene.Bounds(), nukePalette)
			nukeRect(canvas, canvas.Bounds(), nukeInk)
			shift := image.Pt(int(math.Sin(float64(t)*2.3)*amp), int(math.Cos(float64(t)*3.1)*amp*0.6))
			draw.Draw(canvas, canvas.Bounds(), scene, shift, draw.Src)
		}
		nukeRect(canvas, image.Rect(0, 0, nukeWidth, 30), nukeInk)
		nukeRect(canvas, image.Rect(0, 332, nukeWidth, nukeHeight), nukeInk)
		nukeText(canvas, "GARMIN / ATOMIC DELIVERY", 16, 9, nukeWhite, 1)
		clock := fmt.Sprintf("T%+.2f", float64(t)*0.06)
		nukeText(canvas, clock, nukeWidth-16-font.MeasureString(basicfont.Face7x13, clock).Ceil(), 9, nukeYellow, 1)
		labelWidth := font.MeasureString(basicfont.Face7x13, label).Ceil() * 2
		nukeRect(canvas, image.Rect(16, 40, 32+labelWidth, 72), labelBox)
		nukeText(canvas, label, 24, 44, labelInk, 2)
		scale := 2
		if font.MeasureString(basicfont.Face7x13, name).Ceil()*2 > nukeWidth-32 {
			scale = 1
		}
		nameWidth := font.MeasureString(basicfont.Face7x13, name).Ceil() * scale
		nukeText(canvas, name, (nukeWidth-nameWidth)/2, 333+(26-13*scale)/2, nukeWhite, scale)
		animation.Image = append(animation.Image, canvas)
		delay := 6
		if t == 0 {
			delay = 4
		} else if frame == nukeFrames-1 {
			delay = 150
		}
		animation.Delay = append(animation.Delay, delay)
		animation.Disposal = append(animation.Disposal, gif.DisposalNone)
	}
	var encoded bytes.Buffer
	if err := gif.EncodeAll(&encoded, animation); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func nukeRect(dst *image.Paletted, rect image.Rectangle, ink uint8) {
	rect = rect.Intersect(dst.Bounds())
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		row := dst.Pix[dst.PixOffset(rect.Min.X, y):dst.PixOffset(rect.Max.X, y)]
		for x := range row {
			row[x] = ink
		}
	}
}

func nukeEllipse(dst *image.Paletted, cx, cy, rx, ry int, ink uint8) {
	for y := max(-ry, dst.Rect.Min.Y-cy); y <= min(ry, dst.Rect.Max.Y-1-cy); y++ {
		width := int(float64(rx) * math.Sqrt(max(0, 1-float64(y*y)/float64(ry*ry))))
		nukeRect(dst, image.Rect(cx-width, cy+y, cx+width+1, cy+y+1), ink)
	}
}

func nukeLine(dst *image.Paletted, x0, y0, x1, y1, radius int, ink uint8) {
	steps := max(1, int(math.Max(math.Abs(float64(x1-x0)), math.Abs(float64(y1-y0)))))
	for step := 0; step <= steps; step++ {
		nukeEllipse(dst, x0+(x1-x0)*step/steps, y0+(y1-y0)*step/steps, radius, radius, ink)
	}
}

// nukeText draws pixel-scaled text with its top-left corner at x, y.
func nukeText(dst *image.Paletted, text string, x, y int, ink uint8, scale int) {
	mask := image.NewAlpha(image.Rect(0, 0, font.MeasureString(basicfont.Face7x13, text).Ceil(), 13))
	(&font.Drawer{Dst: mask, Src: image.Opaque, Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}).DrawString(text)
	for py := range 13 {
		for px := range mask.Rect.Dx() {
			if mask.AlphaAt(px, py).A > 127 {
				nukeRect(dst, image.Rect(x+px*scale, y+py*scale, x+(px+1)*scale, y+(py+1)*scale), ink)
			}
		}
	}
}
