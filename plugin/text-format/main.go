// Command text-format is a thrift compiler plugin generating the text form
// of the go types, following the text annotations, see
// types/annotation/text.thrift.
//
// Every enum gets the TextForm method and every struct annotated with
// text.Format the AppendTextForm method, implementing text.GeneratedEnum and
// text.GeneratedStruct, and their pointers the ParseTextForm method,
// implementing text.TextFormParser: the text.Enum and text.Struct wrappers
// only accept the types it generated the methods of. The annotations are
// validated when generating the code, an invalid annotation fails the
// generation.
//
// The code is rendered by text.go.tmpl.
//
// The plugin writes a <program>-text.go file next to the code of the go
// generator, whose options it reads:
//
//	thrift --gen go:package_prefix=github.com/acme/ \
//		-plugin text-format=plugin/text-format/run.sh \
//		-plugin-out text-format=. \
//		service.thrift
//
// run.sh builds the plugin on first use.
package main

import (
	"context"

	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
)

func main() {
	plugin.Execute(context.Background(), textFormat{})
}
