package main

import (
	"github.com/lxn/walk"
	"testing"
)

func TestCenterBounds(t *testing.T) {
	for _, dpi := range []int{96, 120, 144, 192} {
		for _, area := range []walk.Rectangle{
			{Width: 1366, Height: 768 - dpi/2},
			{X: -1920, Y: 48, Width: 1920, Height: 1032},
			{X: 1920, Y: -400, Width: 3840, Height: 2064},
		} {
			got := centerBounds(area, dpi)
			width := min(area.Width, (785*dpi+48)/96)
			height := min(area.Height, (690*dpi+48)/96)
			if got.Width != width || got.Height != height || got.X != area.X+(area.Width-width)/2 || got.Y != area.Y+(area.Height-height)/2 {
				t.Errorf("dpi %d area %+v got %+v", dpi, area, got)
			}
		}
	}
}
