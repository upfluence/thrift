// Types with invalid validate annotations, see ValidateTest.thrift. The
// validate plugin of the go library fails to generate their code.

include "types/annotation/validate.thrift"
include "ValidateTest.thrift"

namespace * validateinvalidtest

struct Mismatch {
  @validate.Integer{"minimum": 1}
  1: optional string name;
}

struct Twice {
  @validate.Integer{"minimum": 1}
  @validate.Integer{"maximum": 2}
  1: optional i64 id;
}

struct NestedMismatch {
  1: optional Mismatch inner;
}

struct UniqueStructs {
  @validate.List{"unique": true}
  1: optional list<ValidateTest.Owner> owners;
}
