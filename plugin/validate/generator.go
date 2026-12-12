package main

import (
	_ "embed"
	"strconv"
	"strings"
	"text/template"

	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/validate"
	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"

	"github.com/upfluence/thrift/plugin/internal/gocode"
)

const (
	validatePackage = "types/annotation/validate"
	methodName      = "AppendViolations"
)

// reservedNames are the identifiers of the generated code an import must not
// shadow.
var reservedNames = []string{"validate", "thrift", "math", "p", "path", "vs", "v", "ok"}

type validatePlugin struct{}

func (validatePlugin) GenerateCode(_ thrift.Context, req *plugin.GenerateCodeRequest) (*plugin.GenerateCodeResponse, error) {
	return gocode.Generate(
		req,
		"validate",
		"validate",
		func(req *plugin.GenerateCodeRequest) ([]byte, error) { return newGenerator(req).generate() },
	)
}

type generator struct {
	file *gocode.File

	structs map[string]*structType
	enums   map[string]*thrift.EnumDefinition
	holds   map[string]bool
}

func newGenerator(req *plugin.GenerateCodeRequest) *generator {
	return &generator{
		file:    gocode.NewFile(req, reservedNames...),
		structs: make(map[string]*structType),
		enums:   make(map[string]*thrift.EnumDefinition),
		holds:   make(map[string]bool),
	}
}

//go:embed validate.go.tmpl
var fileTmplSrc string

var fileTmpl = template.Must(
	template.New("validate").Funcs(template.FuncMap{"quote": strconv.Quote}).Parse(fileTmplSrc),
)

// fileData is the generated file of a program.
type fileData struct {
	Package  string
	Imports  []gocode.Import
	Checkers []checkerData
	Structs  []structData
}

// checkerData is the package variable holding the checker of a field.
type checkerData struct {
	Name string
	Expr string
}

type structData struct {
	GoName string
	// Fields are the fields holding a rule or a struct holding one.
	Fields []fieldData
}

type fieldData struct {
	Name string
	// Open opens the block checking the field when it is set, empty when the
	// field is always checked.
	Open string
	// Value is the value of the field.
	Value string
	// Checker is the variable holding the checker of the rule of the field,
	// empty without rule.
	Checker string
	// Walk walks the structs held by the field, nil when none holds a rule.
	Walk *walkData
}

// walkData walks the structs held by a value.
type walkData struct {
	// Kind is struct, list or map.
	Kind  string
	Depth int
	// Value is the walked value, Path the path locating it.
	Value string
	Path  string
	// PathVar is the variable holding the path of a list or a map, Path
	// when it is a variable already.
	PathVar string

	// Receiver is the struct pointer of a struct.
	Receiver string
	// Keys is the validate.Keys of a map.
	Keys string
	// Elem walks the elements of a list or a set, or the values of a map.
	Elem *walkData
	// Key walks the keys of a map.
	Key *walkData
}

func (g *generator) generate() ([]byte, error) {
	if len(g.file.Program.Structs) == 0 {
		return nil, nil
	}

	data := fileData{Package: g.file.Package()}

	for _, name := range gocode.SortedKeys(g.file.Program.Structs) {
		sd, checkers, err := g.structData(gocode.TypeName{Program: g.file.Program, Name: name})

		if err != nil {
			return nil, err
		}

		data.Structs = append(data.Structs, sd)
		data.Checkers = append(data.Checkers, checkers...)
	}

	g.file.ThriftImport(validatePackage)
	data.Imports = g.file.Imports()

	return gocode.Render(fileTmpl, data)
}

func (g *generator) structData(tn gocode.TypeName) (structData, []checkerData, error) {
	st, err := g.structType(tn)

	if err != nil {
		return structData{}, nil, err
	}

	var (
		res      = structData{GoName: gocodegen.Publicize(tn.Name)}
		checkers []checkerData
	)

	for _, f := range st.fields {
		fd, checker, err := g.fieldData(st, f)

		if err != nil {
			return structData{}, nil, errors.Wrapf(err, "struct %s", st.def.CanonicalName())
		}

		if checker != nil {
			checkers = append(checkers, *checker)
		}

		if fd.Checker != "" || fd.Walk != nil {
			res.Fields = append(res.Fields, fd)
		}
	}

	return res, checkers, nil
}

func (g *generator) fieldData(st *structType, f *field) (fieldData, *checkerData, error) {
	var (
		goName = gocodegen.PublicizeField(f.def.Name)
		res    = fieldData{Name: f.def.Name}
	)

	if goName == methodName {
		return fieldData{}, nil, errors.Wrapf(
			validate.ErrInvalidDefinition,
			"field %s: its go name conflicts with the %s method",
			f.def.Name,
			methodName,
		)
	}

	g.fieldAccess(st, f, goName, &res)

	var checker *checkerData

	if f.rule != nil || f.ruleErr != nil {
		c, err := g.checker(st, f, goName)

		if err != nil {
			return fieldData{}, nil, err
		}

		checker = &c
		res.Checker = c.Name
	}

	walked, err := g.walked(f.typ)

	if err != nil || !walked {
		return res, checker, err
	}

	res.Walk = g.walk(f.typ, res.Value, "path.Field("+strconv.Quote(f.def.Name)+")", 1)

	// The walk of a container skips the empty ones already.
	if res.Checker == "" && res.Open == "if "+res.Value+" != nil {" {
		res.Open = ""
	}

	return res, checker, nil
}

// fieldAccess sets the block and the value of the field f, mirroring the
// declaration of the go generator: the unions set at most one field, the
// structs are pointers, and the optional fields are pointers unless they
// hold a default value, as any field annotated with cpp.ref.
func (g *generator) fieldAccess(st *structType, f *field, goName string, res *fieldData) {
	expr := "p." + goName

	switch {
	case f.typ.Kind == gocode.StructKind:
		res.Value = expr

		// The go generator declares a typedef of a struct as a pointer, the
		// field being a pointer to it.
		if f.typ.Typedef != nil {
			res.Open = "if " + expr + " != nil {"
			res.Value = "(*" + g.file.Qualify(*f.typ.Name) + ")(*" + expr + ")"
		}
	case st.def.IsUnion:
		res.Open = "if p.IsSet" + goName + "() {"
		res.Value = "p.Get" + goName + "()"
	case f.cppRef || (f.def.Requiredness == thrift.RequirednessOptional && !isContainer(f.typ)):
		res.Open = "if v, ok := validate.Optional[" + g.file.GoType(f.typ) + "](" + expr + "); ok {"
		res.Value = "v"
	case f.def.Requiredness == thrift.RequirednessOptional:
		res.Open = "if " + expr + " != nil {"
		res.Value = expr
	default:
		res.Value = expr
	}
}

func isContainer(t *gocode.Type) bool {
	switch t.Kind {
	case gocode.ListKind, gocode.SetKind, gocode.MapKind:
		return true
	}

	return false
}

// checker validates the rule of the field f and returns the variable holding
// its checker.
func (g *generator) checker(st *structType, f *field, goName string) (checkerData, error) {
	t, err := g.validateType(f.typ)

	if err != nil {
		return checkerData{}, err
	}

	if _, err := validate.CompileField(f.def, *t); err != nil {
		return checkerData{}, err
	}

	expr, err := g.checkerExpr(f.rule, f.typ)

	if err != nil {
		return checkerData{}, errors.Wrapf(err, "field %s", f.def.Name)
	}

	return checkerData{Name: "validate" + gocodegen.Publicize(st.Name) + goName, Expr: expr}, nil
}

// walk returns the walk of the structs held by value, of type t, located at
// path.
func (g *generator) walk(t *gocode.Type, value, path string, depth int) *walkData {
	var (
		d   = strconv.Itoa(depth)
		res = walkData{Depth: depth, Value: value, Path: path, PathVar: path}
	)

	if strings.Contains(path, "(") {
		res.PathVar = "path" + d
	}

	switch t.Kind {
	case gocode.StructKind:
		res.Kind = "struct"
		res.Receiver = value

		// The elements typed after a typedef of a struct are pointers of
		// another type, see fieldAccess.
		if t.Typedef != nil {
			res.Receiver = "(*" + g.file.Qualify(*t.Name) + ")(" + value + ")"
		}
	case gocode.ListKind, gocode.SetKind:
		res.Kind = "list"
		res.Elem = g.walk(t.Elem, "e"+d, res.PathVar+".Index(i"+d+")", depth+1)
	case gocode.MapKind:
		res.Kind = "map"
		res.Keys = g.keysExpr(t.Key)

		if ok, _ := g.walked(t.Key); ok {
			res.Key = g.walk(t.Key, "k"+d, "entryPath"+d, depth+1)
		}

		if ok, _ := g.walked(t.Value); ok {
			res.Elem = g.walk(t.Value, value+"[k"+d+"]", "entryPath"+d, depth+1)
		}
	}

	return &res
}
