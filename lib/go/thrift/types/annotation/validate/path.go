//go:build go1.22

package validate

import (
	"strconv"
	"strings"
)

type segmentKind uint8

const (
	fieldSegment segmentKind = iota + 1
	indexSegment
	// textKeySegment is a key formatted already, see Path.Key.
	textKeySegment
	stringKeySegment
	integerKeySegment
	numberKeySegment
	boolKeySegment
	opaqueKeySegment
)

// segment is the last element of a path. Its text is only built when a
// violation is reported.
type segment struct {
	kind  segmentKind
	name  string
	num   int64
	float float64
	// stamp orders the writes of the segments of a stack.
	stamp uint64
}

func (s segment) write(b *strings.Builder) {
	switch s.kind {
	case fieldSegment:
		if b.Len() > 0 {
			b.WriteByte('.')
		}

		b.WriteString(s.name)

		return
	case indexSegment, integerKeySegment:
		b.WriteByte('[')
		b.WriteString(strconv.FormatInt(s.num, 10))
	case textKeySegment:
		b.WriteByte('[')
		b.WriteString(s.name)
	case stringKeySegment:
		b.WriteByte('[')
		b.WriteString(quote(s.name))
	case numberKeySegment:
		b.WriteByte('[')
		b.WriteString(formatFloat(s.float))
	case boolKeySegment:
		b.WriteByte('[')
		b.WriteString(strconv.FormatBool(s.num != 0))
	case opaqueKeySegment:
		b.WriteString("[?")
	}

	b.WriteByte(']')
}

// stack holds the segments of the paths of a validation, the validators
// walking the values depth first.
type stack struct {
	segments []segment
	clock    uint64

	buf [8]segment
}

func newStack() *stack {
	var st stack

	st.segments = st.buf[:0]

	return &st
}

// Path locates a value from the validated struct. The paths of a validation
// share their segments: building a path overwrites the paths built from the
// same parent before it, whose text can not be built anymore. The validators
// walk the values depth first, so the paths are never built twice, and the
// paths of the valid values cost nothing.
//
// The zero Path locates the validated struct, as RootPath which shares the
// segments of its paths.
type Path struct {
	st    *stack
	depth int
	stamp uint64
}

// RootPath returns the path of a validated struct.
func RootPath() Path {
	return Path{st: newStack()}
}

func (p Path) push(s segment) Path {
	st := p.st

	if st == nil {
		st = newStack()
	}

	st.clock++
	s.stamp = st.clock
	st.segments = append(st.segments[:p.depth], s)

	return Path{st: st, depth: p.depth + 1, stamp: st.clock}
}

// Field returns the path of the field name of the struct at p.
func (p Path) Field(name string) Path {
	return p.push(segment{kind: fieldSegment, name: name})
}

// Index returns the path of the element i of the list or the set at p.
func (p Path) Index(i int) Path {
	return p.push(segment{kind: indexSegment, num: int64(i)})
}

// Key returns the path of the entry of key key of the map at p, the key
// being formatted already. See Keys.Path to format it lazily.
func (p Path) Key(key string) Path {
	return p.push(segment{kind: textKeySegment, name: key})
}

// String returns the text of p, e.g. owners[2].id or labels["a"]. It panics
// when a segment of p was overwritten.
func (p Path) String() string {
	if p.depth == 0 {
		return ""
	}

	var b strings.Builder

	for _, s := range p.st.segments[:p.depth] {
		if s.stamp > p.stamp {
			panic("validate: the path was overwritten by another path built from its parent")
		}

		s.write(&b)
	}

	return b.String()
}

func (p Path) violation(rule, msg string) *Violation {
	return &Violation{Path: p.String(), Rule: rule, Message: msg}
}
