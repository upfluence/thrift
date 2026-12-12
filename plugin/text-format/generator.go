package main

import (
	"bytes"
	_ "embed"
	"go/format"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"
	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
)

const textPackage = "types/annotation/text"

// reservedNames are the identifiers of the generated code an import must not
// shadow.
var reservedNames = []string{"text", "strconv", "b", "p", "s", "v", "i", "e", "sc", "err", "start"}

type textFormat struct{}

func (textFormat) GenerateCode(_ thrift.Context, req *plugin.GenerateCodeRequest) (*plugin.GenerateCodeResponse, error) {
	res := plugin.GenerateCodeResponse{Files: make(map[string][]byte)}

	// The code of the thrift types is shipped with the go library.
	if req.Language != "go" || req.Program.Stdlib {
		return &res, nil
	}

	if _, ok := req.Options["ignore_initialisms"]; ok {
		return nil, errors.New("text-format: the ignore_initialisms option is not supported")
	}

	src, err := newGenerator(req).generate()

	if err != nil {
		return nil, errors.Wrapf(err, "text-format: %s", req.Program.Path)
	}

	if src != nil {
		res.Files[filepath.Join(
			program_definition.GoPackagePath(req.Program),
			req.Program.Name+"-text.go",
		)] = src
	}

	return &res, nil
}

type generator struct {
	program   *program_definition.ProgramDefinition
	scope     gocodegen.Scope
	localPath string

	// imports maps the import paths to their package names.
	imports   map[string]string
	usedNames map[string]struct{}

	enums    map[string]*enumType
	structs  map[string]*structType
	visiting map[string]bool
}

func newGenerator(req *plugin.GenerateCodeRequest) *generator {
	g := generator{
		program:   req.Program,
		scope:     plugin.BuildGoScope(req),
		imports:   make(map[string]string),
		usedNames: make(map[string]struct{}),
		enums:     make(map[string]*enumType),
		structs:   make(map[string]*structType),
		visiting:  make(map[string]bool),
	}

	g.localPath = g.importPath(req.Program)

	for _, names := range [][]string{gocodegen.PredeclaredIdentifiers, reservedNames} {
		for _, name := range names {
			g.usedNames[name] = struct{}{}
		}
	}

	return &g
}

func (g *generator) importPath(p *program_definition.ProgramDefinition) string {
	return g.scope.ImportPath(program_definition.GoPackagePath(p), p.Stdlib)
}

// qualify returns the go name of tn in the generated file.
func (g *generator) qualify(tn typeName) string {
	var (
		name = gocodegen.Publicize(tn.name)
		p    = g.importPath(tn.program)
	)

	if p == g.localPath {
		return name
	}

	pkg, ok := g.imports[p]

	if !ok {
		base := program_definition.GoPackageName(tn.program)
		pkg = base

		for i := 0; ; i++ {
			if _, ok := g.usedNames[pkg]; !ok {
				break
			}

			pkg = base + strconv.Itoa(i)
		}

		g.imports[p] = pkg
		g.usedNames[pkg] = struct{}{}
	}

	return pkg + "." + name
}

// goType returns the go type of a field of type ft, not a struct.
func (g *generator) goType(ft fieldType) string {
	switch {
	case ft.goType != nil:
		return g.qualify(*ft.goType)
	case ft.kind == text.EnumField:
		return g.qualify(ft.enum.typeName)
	case ft.kind == text.StringField:
		return "string"
	}

	return "int" + strconv.Itoa(ft.bits)
}

//go:embed text.go.tmpl
var fileTmplSrc string

var fileTmpl = template.Must(
	template.New("text").Funcs(template.FuncMap{
		"quote":    strconv.Quote,
		"quoteAll": quoteAll,
		"convert":  convert,
	}).Parse(fileTmplSrc),
)

// fileData is the generated file of a program.
type fileData struct {
	Package string
	Strconv bool
	Imports []importData
	Enums   []enumData
	Structs []structData
}

type importData struct {
	// Name is empty when it is the last element of Path.
	Name string
	Path string
}

type enumData struct {
	Name   string
	GoName string
	Values []enumValueData
}

type enumValueData struct {
	Const string
	// Text is the canonical text form, Texts all the accepted ones.
	Text  string
	Texts []string
}

func quoteAll(ss []string) string {
	qs := make([]string, len(ss))

	for i, s := range ss {
		qs[i] = strconv.Quote(s)
	}

	return strings.Join(qs, ", ")
}

// convert returns the conversion of v to the go type typ, v if typ is empty.
func convert(typ, v string) string {
	if typ == "" {
		return v
	}

	return typ + "(" + v + ")"
}

func (g *generator) generate() ([]byte, error) {
	data := fileData{Package: program_definition.GoPackageName(g.program)}

	for _, name := range sortedKeys(g.program.Enums) {
		et, err := g.enumType(typeName{program: g.program, name: name})

		if err != nil {
			return nil, err
		}

		data.Enums = append(data.Enums, enumDataOf(et))
	}

	for _, name := range sortedKeys(g.program.Structs) {
		st, err := g.structType(typeName{program: g.program, name: name})

		if err != nil {
			return nil, err
		}

		if st.codec == nil {
			continue
		}

		sd := g.structData(st)

		for _, l := range sd.Leaves {
			data.Strconv = data.Strconv || l.Kind == leafKinds[text.IntegerField]
		}

		data.Structs = append(data.Structs, sd)
	}

	if len(data.Enums) == 0 && len(data.Structs) == 0 {
		return nil, nil
	}

	// The imports are known once the types are qualified.
	data.Imports = append(data.Imports, importData{Path: g.scope.ThriftImport() + "/" + textPackage})

	for _, p := range sortedKeys(g.imports) {
		imp := importData{Path: p}

		if pkg := g.imports[p]; pkg != path.Base(p) {
			imp.Name = pkg
		}

		data.Imports = append(data.Imports, imp)
	}

	var buf bytes.Buffer

	if err := fileTmpl.Execute(&buf, data); err != nil {
		return nil, errors.Wrap(err, "execute the template")
	}

	src, err := format.Source(buf.Bytes())

	if err != nil {
		return nil, errors.Wrapf(err, "format the generated code:\n%s", buf.Bytes())
	}

	return src, nil
}

func enumDataOf(et *enumType) enumData {
	res := enumData{Name: et.name, GoName: gocodegen.Publicize(et.name)}

	for _, v := range et.codec.Values() {
		res.Values = append(
			res.Values,
			enumValueData{Const: res.GoName + "_" + v.Name, Text: v.Texts[0], Texts: v.Texts},
		)
	}

	return res
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))

	for k := range m {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	return keys
}
