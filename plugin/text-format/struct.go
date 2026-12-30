package main

import (
	"strings"

	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"
	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"

	"github.com/upfluence/thrift/plugin/internal/gocode"
)

// structData is the struct annotated with Format of the template.
type structData struct {
	Name    string
	GoName  string
	Pattern string

	// Leading is the literal starting the pattern.
	Leading string
	// Leaves are the integer, string and enum fields of the pattern, the
	// patterns of its struct fields inlined.
	Leaves []leafData
	// Pointers are the struct fields holding leaves.
	Pointers []pointerData

	AppendVars []string
	ParseVars  []string
}

type leafData struct {
	Index int
	// Path is the path of the field joined by dots, e.g. "entity.id".
	Path string
	// Expr is the selector of the field from the struct, e.g. ".Entity.ID".
	Expr string
	// Sep is the literal following the field, empty for the last segment.
	Sep  string
	Kind string
	Bits int

	// AppendEnum is the enum value to format, AppendString the string.
	AppendEnum   string
	AppendString string
	// ParseEnum is the enum to parse the text in.
	ParseEnum string
	// Conv is the go type to convert the parsed integer or string to, empty
	// for the predeclared types.
	Conv string
}

type pointerData struct {
	Path   string
	Expr   string
	GoType string
}

var leafKinds = map[text.FieldKind]string{
	text.EnumField:    "enum",
	text.IntegerField: "integer",
	text.StringField:  "string",
}

func (g *generator) structData(st *structType) structData {
	var (
		res = structData{
			Name:    st.Name,
			GoName:  gocodegen.Publicize(st.Name),
			Pattern: st.codec.Pattern(),
		}
		segs = st.codec.Segments()
		seen = make(map[string]struct{})

		hasEnum, hasInt, hasChecked bool
	)

	for i, seg := range segs {
		if len(seg.Path) == 0 {
			if i == 0 {
				res.Leading = seg.Literal
			}

			continue
		}

		l := leafData{Index: len(res.Leaves), Path: strings.Join(seg.Path, ".")}

		if i+1 < len(segs) {
			l.Sep = segs[i+1].Literal
		}

		var (
			typ fieldType
			cur = st
		)

		for j, name := range seg.Path {
			f := cur.fields[name]
			l.Expr += "." + f.goName

			if j == len(seg.Path)-1 {
				typ = f.typ

				break
			}

			if _, ok := seen[l.Expr]; !ok {
				seen[l.Expr] = struct{}{}
				res.Pointers = append(
					res.Pointers,
					pointerData{
						Path:   strings.Join(seg.Path[:j+1], "."),
						Expr:   l.Expr,
						GoType: g.file.Qualify(f.typ.strct.TypeName),
					},
				)
			}

			cur = f.typ.strct
		}

		g.fillLeaf(&l, typ)

		hasEnum = hasEnum || typ.kind == text.EnumField
		hasInt = hasInt || typ.kind == text.IntegerField
		hasChecked = hasChecked || (typ.kind == text.StringField && l.Sep != "")

		res.Leaves = append(res.Leaves, l)
	}

	res.AppendVars = declarations(map[string]bool{
		"s string":  hasEnum,
		"start int": hasChecked,
		"err error": hasEnum || hasChecked,
	})
	res.ParseVars = declarations(map[string]bool{"i int64": hasInt, "err error": hasEnum || hasInt})

	return res
}

// fillLeaf sets the expressions formatting and parsing the leaf l of type
// typ.
func (g *generator) fillLeaf(l *leafData, typ fieldType) {
	l.Kind = leafKinds[typ.kind]
	l.Bits = typ.bits

	switch typ.kind {
	case text.EnumField:
		l.AppendEnum = "p" + l.Expr
		l.ParseEnum = "v" + l.Expr

		// The typedefs of enums do not inherit their methods.
		if typ.goType != nil {
			enum := g.file.Qualify(typ.enum.TypeName)

			l.AppendEnum = enum + "(" + l.AppendEnum + ")"
			l.ParseEnum = "(*" + enum + ")(&" + l.ParseEnum + ")"
		}
	case text.IntegerField:
		if goType := g.goType(typ); goType != "int64" {
			l.Conv = goType
		}
	case text.StringField:
		l.AppendString = "p" + l.Expr

		if typ.goType != nil {
			l.AppendString = "string(" + l.AppendString + ")"
			l.Conv = g.goType(typ)
		}
	}
}

// declarations returns the variable declarations whose flag is set, sorted.
func declarations(vars map[string]bool) []string {
	var res []string

	for _, decl := range gocode.SortedKeys(vars) {
		if vars[decl] {
			res = append(res, decl)
		}
	}

	return res
}
