// Command validate is a thrift compiler plugin generating the validation of
// the go structs, following the validate annotations, see
// types/annotation/validate.thrift.
//
// Every struct, union and exception gets the AppendViolations method,
// implementing validate.Validatable: it checks the fields holding a rule and
// walks the nested structs holding one. The rules are compiled into
// checkers, package variables typed after the go types of their fields. The
// annotations are validated when generating the code, an invalid annotation
// fails the generation.
//
// The plugin writes a <program>-validate.go file next to the code of the go
// generator, whose options it reads:
//
//	thrift --gen go:package_prefix=github.com/acme/ \
//		-plugin validate=plugin/validate/run.sh \
//		-plugin-out validate=. \
//		service.thrift
//
// The code is rendered by validate.go.tmpl, run.sh builds the plugin on
// first use.
package main

import (
	"context"

	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
)

func main() {
	plugin.Execute(context.Background(), validatePlugin{})
}
