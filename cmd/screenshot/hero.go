package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// The hero GIF: the same review page on four kinds of work, one after the
// other, so the first image a reader sees is not only a diff. Each scene is a
// capture another flow wrote (`make gifs` and `make shots` write them first).
var heroScenes = []string{
	"markdown-block.gif",  // a doc
	"stop-goal-plan.png",  // a plan
	"external-region.gif", // a running page
	"questions.gif",       // a diff
}

// heroStillCs is how long a scene that is one image stays up, in hundredths
// of a second.
const heroStillCs = 300

type heroFrame struct {
	img     image.Image
	delayCs int
}

// runHero writes hero.gif in dir from the scene captures there. Scenes differ
// in height, so each frame is drawn at the top of a white canvas as tall as
// the tallest GIF scene, and a taller still image is cut off at that height.
func runHero(dir string) {
	var frames []heroFrame
	var h int
	for _, name := range heroScenes {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			log.Fatalf("%v: run `make gifs` and `make shots` first", err)
		}
		if strings.HasSuffix(name, ".png") {
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				log.Fatalf("%s: %v", name, err)
			}
			frames = append(frames, heroFrame{scaleToWidth(img, gifWidth), heroStillCs})
			continue
		}
		g, err := gif.DecodeAll(f)
		f.Close()
		if err != nil {
			log.Fatalf("%s: %v", name, err)
		}
		h = max(h, g.Config.Height)
		for i, frame := range g.Image {
			frames = append(frames, heroFrame{frame, g.Delay[i]})
		}
	}
	var rec gifRec
	for _, fr := range frames {
		canvas := image.NewRGBA(image.Rect(0, 0, gifWidth, h))
		draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(canvas, fr.img.Bounds(), fr.img, fr.img.Bounds().Min, draw.Src)
		rec.addScaled(canvas, fr.delayCs)
	}
	if err := rec.encode(filepath.Join(dir, "hero.gif")); err != nil {
		log.Fatal(err)
	}
}
