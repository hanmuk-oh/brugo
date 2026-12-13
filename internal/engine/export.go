package engine

// What the collection conversions (package convert) need of the file commands.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// ItemJSON is a request as the UI and Bruno's libraries see it.
func ItemJSON(it *model.Item) (map[string]any, error) { return filesItemJSON(it) }

// ItemFromJSON is the reverse of ItemJSON.
func ItemFromJSON(raw []byte) (*model.Item, error) { return filesItem(json.RawMessage(raw)) }

// LoadCollection reads a collection's settings and configuration.
func LoadCollection(dir string) (map[string]any, *model.Root, error) { return filesLoadCollection(dir) }

// LoadFolder reads a folder's settings.
func LoadFolder(dir string, f format.Format) (*model.Root, error) { return filesLoadFolder(dir, f) }

// CollectionFormat tells how a collection's files are written.
func CollectionFormat(root string) format.Format { return filesFormat(root) }

// RenameCollection changes a collection's name, leaving the rest of its file as it is.
func RenameCollection(root, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("name is empty")
	}
	if filesFormat(root) == format.YML {
		file := filepath.Join(root, "opencollection.yml")
		old, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		doc, top, err := ymlParse(old)
		if err != nil {
			return err
		}
		n := ymlString(name)
		if have := ymlGet(top, "info", "name"); have != nil {
			n.HeadComment, n.LineComment, n.FootComment = have.HeadComment, have.LineComment, have.FootComment
		}
		ymlSet(top, n, "info", "name")
		out, err := ymlWrite(doc, old)
		if err != nil {
			return err
		}
		return filesWrite(file, out)
	}
	file := filepath.Join(root, "bruno.json")
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var config map[string]any
	if err := filesDecode(b, &config); err != nil {
		return err
	}
	if config == nil {
		config = map[string]any{}
	}
	config["name"] = name
	out, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return filesWrite(file, append(out, '\n'))
}
