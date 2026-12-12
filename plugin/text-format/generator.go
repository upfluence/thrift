package main

import (
	_ "embed"
	"strconv"
	"strings"
	"text/template"

	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"
	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"

	"github.com/upfluence/thrift/plugin/internal/gocode"
)

const textPackage = "types/annotation/text"

// reservedNames are the identifiers of the generated code an import must not
// shadow.
var reservedNames = []string{"text", "strconv", "b", "p", "s", "v", "i", "e", "sc", "err", "start"}

type textFormat struct{}

func (textFormat) GenerateCode(_ thrift.Context, req *plugin.GenerateCodeRequest) (*plugin.GenerateCodeResponse, error) {
	return gocode.Generate(
		req,
		"text-format",
		"text",
		func(req *plugin.GenerateCodeRequest) ([]byte, error) { return newGenerator(req).generate() },
	)
}

type generator struct {
	file *gocode.File

	enums    map[string]*enumType
	structs  map[string]*structType
	visiting map[string]bool
}

func newGenerator(req *plugin.GenerateCodeRequest) *generator {
	return &generator{
		file:     gocode.NewFile(req, reservedNames...),
		enums:    make(map[string]*enumType),
		structs:  make(map[string]*structType),
		visiting: make(map[string]bool),
	}
}

// goType returns the go type of a field of type ft, not a struct.
func (g *generator) goType(ft fieldType) string {
	switch {
	case ft.goType != nil:
		return g.file.Qualify(*ft.goType)
	case ft.kind == text.EnumField:
		return g.file.Qualify(ft.enum.TypeName)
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
	Imports []gocode.Import
	Enums   []enumData
	Structs []structData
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
	data := fileData{Package: g.file.Package()}

	for _, name := range gocode.SortedKeys(g.file.Program.Enums) {
		et, err := g.enumType(gocode.TypeName{Program: g.file.Program, Name: name})

		if err != nil {
			return nil, err
		}

		data.Enums = append(data.Enums, enumDataOf(et))
	}

	for _, name := range gocode.SortedKeys(g.file.Program.Structs) {
		st, err := g.structType(gocode.TypeName{Program: g.file.Program, Name: name})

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
	g.file.ThriftImport(textPackage)
	data.Imports = g.file.Imports()

	return gocode.Render(fileTmpl, data)
}

func enumDataOf(et *enumType) enumData {
	res := enumData{Name: et.Name, GoName: gocodegen.Publicize(et.Name)}

	for _, v := range et.codec.Values() {
		res.Values = append(
			res.Values,
			enumValueData{Const: res.GoName + "_" + v.Name, Text: v.Texts[0], Texts: v.Texts},
		)
	}

	return res
}
