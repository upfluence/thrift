// Package gocode holds the code shared by the go plugins: it resolves the
// thrift types to the go types declared by the go generator, and tracks the
// imports of the generated file.
package gocode

import (
	"path"
	"slices"
	"strconv"

	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
)

// File is a go file generated next to the code of the go generator, in the
// package of the program.
type File struct {
	Program *program_definition.ProgramDefinition
	Scope   gocodegen.Scope

	localPath string
	// imports maps the import paths to their package names.
	imports map[string]string
	used    map[string]struct{}
}

// NewFile returns the file of the program of req. reserved are the
// identifiers of the generated code an import must not shadow.
func NewFile(req *plugin.GenerateCodeRequest, reserved ...string) *File {
	f := File{
		Program: req.Program,
		Scope:   plugin.BuildGoScope(req),
		imports: make(map[string]string),
		used:    make(map[string]struct{}),
	}

	f.localPath = f.ImportPath(req.Program)

	for _, names := range [][]string{gocodegen.PredeclaredIdentifiers, reserved} {
		for _, name := range names {
			f.used[name] = struct{}{}
		}
	}

	return &f
}

// Package returns the name of the package of the file.
func (f *File) Package() string {
	return program_definition.GoPackageName(f.Program)
}

// ImportPath returns the import path of the package of p.
func (f *File) ImportPath(p *program_definition.ProgramDefinition) string {
	return f.Scope.ImportPath(program_definition.GoPackagePath(p), p.Stdlib)
}

// IsLocal reports whether tn is declared by the program of the file.
func (f *File) IsLocal(tn TypeName) bool {
	return f.ImportPath(tn.Program) == f.localPath
}

// ThriftImport imports the package at rel, relative to the go library of
// thrift, e.g. "types/annotation/text", under the last element of its path.
// The name must be reserved, see NewFile, so no include takes it.
func (f *File) ThriftImport(rel string) {
	p := f.Scope.ThriftImport()

	if rel != "" {
		p += "/" + rel
	}

	f.imports[p] = path.Base(p)
}

// Import imports the package at p, named base unless the name is taken, and
// returns its name.
func (f *File) Import(p, base string) string {
	if name, ok := f.imports[p]; ok {
		return name
	}

	name := base

	for i := 0; ; i++ {
		if _, ok := f.used[name]; !ok {
			break
		}

		name = base + strconv.Itoa(i)
	}

	f.imports[p] = name
	f.used[name] = struct{}{}

	return name
}

// Qualify returns the go name of tn in the file, importing its package.
func (f *File) Qualify(tn TypeName) string {
	name := gocodegen.Publicize(tn.Name)

	if f.IsLocal(tn) {
		return name
	}

	return f.Import(f.ImportPath(tn.Program), program_definition.GoPackageName(tn.Program)) + "." + name
}

// GoType returns the go type of a value of type t, as declared in a
// container or the field of a struct: the structs are pointers. The fields
// declared as pointers, see the go generator, are pointers to this type.
func (f *File) GoType(t *Type) string {
	if t.Typedef != nil {
		return f.Qualify(*t.Typedef)
	}

	switch t.Kind {
	case BoolKind:
		return "bool"
	case I8Kind, I16Kind, I32Kind, I64Kind:
		return "int" + strconv.Itoa(t.Kind.Bits())
	case DoubleKind:
		return "float64"
	case StringKind:
		return "string"
	case BinaryKind:
		return "[]byte"
	case EnumKind:
		return f.Qualify(*t.Name)
	case StructKind:
		return "*" + f.Qualify(*t.Name)
	case ListKind, SetKind:
		return "[]" + f.GoType(t.Elem)
	case MapKind:
		return "map[" + f.GoType(t.Key) + "]" + f.GoType(t.Value)
	}

	return "any"
}

// Import is an import of the file.
type Import struct {
	// Name is empty when it is the last element of Path.
	Name string
	Path string
}

// Imports returns the imports of the file, sorted by path.
func (f *File) Imports() []Import {
	res := make([]Import, 0, len(f.imports))

	for p, name := range f.imports {
		imp := Import{Path: p}

		if name != path.Base(p) {
			imp.Name = name
		}

		res = append(res, imp)
	}

	slices.SortFunc(res, func(a, b Import) int {
		switch {
		case a.Path < b.Path:
			return -1
		case a.Path > b.Path:
			return 1
		}

		return 0
	})

	return res
}
