// Types with invalid text annotations, see TextTest.thrift. The text-format
// plugin of the go library fails to generate their code.

include "types/annotation/text.thrift"
include "TextTest.thrift"

namespace * textinvalidtest

@text.Format{"pattern": "{id}"}
struct OptionalField {
  1: optional i64 id;
}

@text.Format{"pattern": "{id}"}
union Union {
  1: i64 id;
}

@text.Format{"pattern": "{type}_{entity_id}"}
struct SeparatorConflict {
  1: required TextTest.Type type;
  2: required i64           entity_id;
}

@text.Format{"pattern": "{id}:{child}"}
struct Loop {
  1: required i64  id;
  2: required Loop child;
}

@text.Format{"pattern": "{plain}"}
struct NestedUnannotated {
  1: required TextTest.Unannotated plain;
}
