package main

import (
	"image/png"
	"log"
	"os"
	"path/filepath"
)

// The "How it works" GIF: one run, stop by stop, as its reviewer sees it. Each
// frame is a page the run served, captured by the browser test that drives it
// (`make shots`): the run page's own timeline at each stop, and the review
// page waiting there.
var timelineFrames = []struct {
	file string
	hold int // hundredths of a second
}{
	{"timeline-1-goal.png", 200},
	{"timeline-1b-goal-page.png", 260},
	{"timeline-2-build.png", 200},
	{"timeline-3-review.png", 200},
	{"stop-code-review.png", 260},
	{"timeline-4-last-review.png", 200},
	{"stop-last-review.png", 260},
	{"timeline-5-done.png", 320},
}

// runTimeline writes run-timeline.gif in dir from the captures there.
func runTimeline(dir string) {
	var rec gifRec
	for _, f := range timelineFrames {
		in, err := os.Open(filepath.Join(dir, f.file))
		if err != nil {
			log.Fatalf("%v: run `make shots` first", err)
		}
		img, err := png.Decode(in)
		in.Close()
		if err != nil {
			log.Fatalf("%s: %v", f.file, err)
		}
		rec.addFrame(img, f.hold, 960)
	}
	if err := rec.encode(filepath.Join(dir, "run-timeline.gif")); err != nil {
		log.Fatal(err)
	}
}
