package methods

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"

	"github.com/monobuild/monobuild/internal/version"
)

// CreateMarkerFile writes a new marker in the current directory; it fails if the marker exists
func CreateMarkerFile(markerFileName string) error {
	directory, err := os.Getwd()
	if err != nil {
		return err
	}
	content, err := json.Marshal(struct {
		Commands    []string          `json:"commands"`
		Environment map[string]string `json:"environment"`
		Label       string            `json:"label"`
	}{
		Commands:    []string{"echo new marker"},
		Environment: map[string]string{"MONOBUILD_VERSION": version.Number},
		Label:       filepath.Base(directory),
	}, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}

	file, err := os.OpenFile(markerFileName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(content, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
