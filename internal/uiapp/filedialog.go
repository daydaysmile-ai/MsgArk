package uiapp

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

func openSingleFile(title, filterName, ext string, done func(string)) error {
	return desktop.OpenFiles(desktop.OpenFileOptions{
		Title: title,
		Filters: []desktop.FileFilter{
			{Name: filterName, Pattern: "*." + ext},
		},
	}, func(files []gfx.FileDropFile, err error) {
		if err != nil || len(files) == 0 {
			return
		}
		if p := ui.FilePath(files[0]); p != "" {
			done(p)
		}
	})
}
