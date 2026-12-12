// Types exercising the text codecs of the libraries on the typedefs and the
// types declared by another program, see TextTest.thrift.

include "types/annotation/text.thrift"
include "TextTest.thrift"

namespace * textincludetest

typedef i64           EntityID
typedef string        Label
typedef TextTest.Type Kind

@text.Format{"pattern": "{kind}#{id}#{label}"}
struct Typed {
  1: required Kind     kind;
  2: required EntityID id;
  3: required Label    label;
}

@text.Format{"pattern": "{wrapped}|{handle}"}
struct Remote {
  1: required TextTest.Wrapped wrapped;
  2: required TextTest.Handle  handle;
}

@text.Format{"pattern": "constant"}
struct Constant {
  1: optional i64 id;
}
