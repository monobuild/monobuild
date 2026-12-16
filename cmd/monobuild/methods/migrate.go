package methods

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/monobuild/monobuild"
	"github.com/monobuild/monobuild/daemon"
	"go.yaml.in/yaml/v3"
)

// deprecation is printed by both migrations; with them goes the yaml dependency
const deprecation = "monobuild: migrate is temporary; a later release removes it, so convert all YAML files now"

// Migrate converts the YAML markers below the current directory to JSON, in place
func Migrate(markerName string) error {
	fmt.Fprintln(os.Stderr, deprecation)
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		marker := filepath.Join(path, markerName)
		content, err := os.ReadFile(marker)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if jsontext.Value(content).IsValid() {
			return nil // already converted
		}
		converted, err := yamlToJSON(content, &monobuild.BuildConfiguration{}, nil)
		if err != nil {
			return fmt.Errorf("%s: %w", marker, err)
		}
		if err := replaceFile(marker, converted); err != nil {
			return err
		}
		fmt.Println("converted", marker)
		return nil
	})
}

// MigrateDaemonConfig converts the YAML daemon configuration (configPath or the default daemon.yaml) into a .json file next to it
func MigrateDaemonConfig(configPath string) error {
	fmt.Fprintln(os.Stderr, deprecation)
	if configPath == "" {
		p, err := daemon.DefaultConfigPath()
		if err != nil {
			return err
		}
		configPath = strings.TrimSuffix(p, ".json") + ".yaml"
	}
	ext := filepath.Ext(configPath)
	if ext != ".yaml" && ext != ".yml" {
		return fmt.Errorf("%s: give the YAML file with -daemon-config", configPath)
	}
	content, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	converted, err := yamlToJSON(content, &daemon.Config{}, daemon.ConfigOptions)
	if err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}
	target := strings.TrimSuffix(configPath, ext) + ".json"
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // never overwrite a JSON configuration
	if err != nil {
		return err
	}
	_, err = file.Write(converted)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	fmt.Printf("converted %s to %s; check it, then delete %s and restart the daemon (with `monobuild daemon install` if the service names the old file)\n", configPath, target, configPath)
	return nil
}

// yamlToJSON decodes YAML into target as the YAML decoder did and returns target as indented JSON.
// Each scalar goes over as its text, so a string keeps its exact form (PORT: 08080), and the options
// below let numbers, booleans and durations come from that text. An unknown key is an error,
// because the JSON would drop it.
func yamlToJSON(content []byte, target any, opts json.Options) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return nil, err
	}
	if hasComments(&root) {
		fmt.Fprintln(os.Stderr, "monobuild: JSON has no comments; the comments of the YAML file are not kept")
	}
	var text jsontext.Value
	if len(root.Content) > 0 {
		v, err := scalarsAsText(root.Content[0])
		if err != nil {
			return nil, err
		}
		if text, err = json.Marshal(v); err != nil {
			return nil, err
		}
	} else {
		text = jsontext.Value("{}")
	}
	unmarshalers := json.UnmarshalFunc(yamlBool)
	if given, ok := json.GetOption(opts, json.WithUnmarshalers); ok { // a second WithUnmarshalers would replace them
		unmarshalers = json.JoinUnmarshalers(given, unmarshalers)
	}
	if err := json.Unmarshal(text, target, json.JoinOptions(opts, json.RejectUnknownMembers(true), json.StringifyNumbers(true),
		json.WithUnmarshalers(unmarshalers))); err != nil {
		return nil, err
	}
	out, err := json.Marshal(target, json.OmitZeroStructFields(true), json.Deterministic(true), jsontext.WithIndent("  "),
		json.WithMarshalers(json.MarshalFunc(func(d time.Duration) ([]byte, error) { return json.Marshal(d.String()) })))
	return append(out, '\n'), err
}

// scalarsAsText turns a YAML node into maps, lists, nil and strings with the text of each scalar
func scalarsAsText(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.AliasNode:
		return scalarsAsText(n.Alias)
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			return nil, nil
		}
		return n.Value, nil
	case yaml.SequenceNode:
		list := make([]any, 0, len(n.Content))
		for _, item := range n.Content {
			v, err := scalarsAsText(item)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	case yaml.MappingNode:
		m := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.Value == "<<" {
				return nil, fmt.Errorf("line %d: merge keys and complex keys cannot be converted; write the values out", key.Line)
			}
			v, err := scalarsAsText(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m[key.Value] = v
		}
		return m, nil
	}
	return nil, fmt.Errorf("line %d: unexpected YAML node", n.Line)
}

// yamlBool takes the booleans that the YAML decoder took for a bool field, also yes, no, on and off of YAML 1.1
func yamlBool(data []byte, b *bool) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.ErrUnsupported
	}
	switch text {
	case "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
		*b = true
		return nil
	case "n", "N", "no", "No", "NO", "off", "Off", "OFF":
		*b = false
		return nil
	}
	v, err := strconv.ParseBool(text)
	if err != nil {
		return fmt.Errorf("%q is not a boolean", text)
	}
	*b = v
	return nil
}

func hasComments(n *yaml.Node) bool {
	if n.HeadComment != "" || n.LineComment != "" || n.FootComment != "" {
		return true
	}
	for _, c := range n.Content {
		if hasComments(c) {
			return true
		}
	}
	return false
}

// replaceFile writes content to path through a temporary file and a rename and keeps the mode of path
func replaceFile(path string, content []byte) error {
	stat, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".monobuild-migrate-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails after the rename, which is fine
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), stat.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
