package gocode

import (
	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift/types/core"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"
)

// TypeName is a type declared by a program.
type TypeName struct {
	Program *program_definition.ProgramDefinition
	Name    string
}

// Kind is the kind of a thrift type.
type Kind int

const (
	BoolKind Kind = iota + 1
	I8Kind
	I16Kind
	I32Kind
	I64Kind
	DoubleKind
	StringKind
	BinaryKind
	EnumKind
	StructKind
	ListKind
	SetKind
	MapKind
)

var scalarKinds = map[type_definition.ScalarType]Kind{
	type_definition.ScalarType_Bool:   BoolKind,
	type_definition.ScalarType_I8:     I8Kind,
	type_definition.ScalarType_I16:    I16Kind,
	type_definition.ScalarType_I32:    I32Kind,
	type_definition.ScalarType_I64:    I64Kind,
	type_definition.ScalarType_Double: DoubleKind,
	type_definition.ScalarType_String: StringKind,
	type_definition.ScalarType_Binary: BinaryKind,
}

var integerBits = map[Kind]int{I8Kind: 8, I16Kind: 16, I32Kind: 32, I64Kind: 64}

// Bits returns the size of an integer kind, 0 for the other kinds.
func (k Kind) Bits() int {
	return integerBits[k]
}

// Type is a thrift type, its typedefs resolved.
type Type struct {
	Kind Kind
	// Name is the declaration of an enum or a struct, nil for the other
	// kinds.
	Name *TypeName
	// Typedef is the typedef the type is referenced through, nil when it is
	// referenced directly. The go generator declares the typedef as a type
	// of its own, without the methods of the type.
	Typedef *TypeName

	// Elem is the type of the elements of a list or a set.
	Elem *Type
	// Key and Value are the types of the keys and the values of a map.
	Key   *Type
	Value *Type
}

// Resolve returns the type td used in p, nil for void.
func Resolve(p *program_definition.ProgramDefinition, td *type_definition.TypeDefinition) (*Type, error) {
	switch {
	case td == nil:
		return nil, nil
	case td.ScalarType != nil:
		if *td.ScalarType == type_definition.ScalarType_Void {
			return nil, nil
		}

		k, ok := scalarKinds[*td.ScalarType]

		if !ok {
			return nil, errors.Newf("unknown scalar type %v", *td.ScalarType)
		}

		return &Type{Kind: k}, nil
	case td.ListType != nil:
		elem, err := Resolve(p, td.ListType.ElementType)

		return &Type{Kind: ListKind, Elem: elem}, err
	case td.SetType != nil:
		elem, err := Resolve(p, td.SetType.ElementType)

		return &Type{Kind: SetKind, Elem: elem}, err
	case td.MapType != nil:
		key, err := Resolve(p, td.MapType.KeyType)

		if err != nil {
			return nil, err
		}

		value, err := Resolve(p, td.MapType.ValueType)

		return &Type{Kind: MapKind, Key: key, Value: value}, err
	case td.ReferenceType != nil:
		return resolveReference(p, td.ReferenceType)
	}

	return nil, errors.New("empty type definition")
}

func resolveReference(p *program_definition.ProgramDefinition, ref *core.Reference) (*Type, error) {
	q, kind := lookup(p, ref)
	tn := TypeName{Program: q, Name: ref.Name}

	switch kind {
	case enumDefinition:
		return &Type{Kind: EnumKind, Name: &tn}, nil
	case structDefinition:
		return &Type{Kind: StructKind, Name: &tn}, nil
	case typedefDefinition:
		t, err := Resolve(q, q.Typedefs[ref.Name])

		if err != nil || t == nil {
			return nil, err
		}

		// A typedef of a typedef is declared as the outer one.
		res := *t
		res.Typedef = &tn

		return &res, nil
	}

	return nil, errors.Newf("unknown type %s.%s", ref.GetNamespace_(), ref.Name)
}

type definitionKind int

const (
	unknownDefinition definitionKind = iota
	structDefinition
	enumDefinition
	typedefDefinition
)

// lookup returns the program declaring the type referenced from p.
func lookup(p *program_definition.ProgramDefinition, ref *core.Reference) (*program_definition.ProgramDefinition, definitionKind) {
	if p == nil {
		return nil, unknownDefinition
	}

	if ns := ref.GetNamespace_(); ns == "" || hasNamespace(p, ns) {
		if _, ok := p.Structs[ref.Name]; ok {
			return p, structDefinition
		}

		if _, ok := p.Enums[ref.Name]; ok {
			return p, enumDefinition
		}

		if _, ok := p.Typedefs[ref.Name]; ok {
			return p, typedefDefinition
		}
	}

	for _, inc := range p.Includes {
		if q, kind := lookup(inc, ref); kind != unknownDefinition {
			return q, kind
		}
	}

	return nil, unknownDefinition
}

func hasNamespace(p *program_definition.ProgramDefinition, ns string) bool {
	for _, candidate := range p.Namespaces {
		if candidate == ns {
			return true
		}
	}

	return false
}

// Namespace returns the namespace of p, as declared in the runtime
// definitions of its types.
func Namespace(p *program_definition.ProgramDefinition) string {
	for _, key := range []string{"*", "go"} {
		if ns := p.Namespaces[key]; ns != "" {
			return ns
		}
	}

	return p.Name
}
