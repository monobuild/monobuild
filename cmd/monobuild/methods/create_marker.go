package methods

import (
	"os"
	"path/filepath"
	"strconv"
	"text/template"
)

// CreateMarkerFile writes a new marker in the current directory; it fails if the marker exists
func CreateMarkerFile(markerFileName string) error {
	directory, err := os.Getwd()
	if err != nil {
		return err
	}

	tmpl, err := template.New("").Funcs(template.FuncMap{"quote": strconv.Quote}).Parse(markerTemplate)
	if err != nil {
		return err
	}

	file, err := os.OpenFile(markerFileName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}

	err = tmpl.Execute(file, struct {
		Directory string
		Version   string
	}{
		filepath.Base(directory),
		versionNumber,
	})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
