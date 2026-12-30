package gocode

import (
	"bytes"
	"go/format"
	"path/filepath"
	"slices"
	"text/template"

	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
)

// GenerateFunc returns the source of the file generated for the program of
// req, nil when the program needs none.
type GenerateFunc func(req *plugin.GenerateCodeRequest) ([]byte, error)

// Generate answers the request of the go plugin name, writing the file
// <program>-<suffix>.go in the package of the program. The other languages
// and the thrift types, whose code is shipped with the go library, are
// skipped.
func Generate(req *plugin.GenerateCodeRequest, name, suffix string, fn GenerateFunc) (*plugin.GenerateCodeResponse, error) {
	res := plugin.GenerateCodeResponse{Files: make(map[string][]byte)}

	if req.Language != "go" || req.Program.Stdlib {
		return &res, nil
	}

	// The plugins name the generated types as the go generator does by
	// default.
	if _, ok := req.Options["ignore_initialisms"]; ok {
		return nil, errors.Newf("%s: the ignore_initialisms option is not supported", name)
	}

	src, err := fn(req)

	if err != nil {
		return nil, errors.Wrapf(err, "%s: %s", name, req.Program.Path)
	}

	if src != nil {
		res.Files[filepath.Join(
			program_definition.GoPackagePath(req.Program),
			req.Program.Name+"-"+suffix+".go",
		)] = src
	}

	return &res, nil
}

// Render executes tmpl with data and formats the result.
func Render(tmpl *template.Template, data any) ([]byte, error) {
	var buf bytes.Buffer

	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, errors.Wrap(err, "execute the template")
	}

	src, err := format.Source(buf.Bytes())

	if err != nil {
		return nil, errors.Wrapf(err, "format the generated code:\n%s", buf.Bytes())
	}

	return src, nil
}

// SortedKeys returns the keys of m, sorted.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))

	for k := range m {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	return keys
}
