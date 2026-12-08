// Types exercising the validators of the libraries, see
// types/annotation/validate.thrift.

include "types/annotation/validate.thrift"

namespace * validatetest

enum Type {
  Company = 0,
  Team    = 1,
  Legacy  = 2,
}

struct Owner {
  @validate.Enum{"defined_only": true, "forbidden": [Type.Legacy]}
  1: required Type type;
  @validate.Integer{"minimum": 1}
  2: required i64  id;
}

struct ListCampaignsRequest {
  @validate.Integer{"minimum": 1, "maximum": 50}
  1:  optional i32                    per_page;
  @validate.List{"max_items": 3, "items": {"integer": {"minimum": 1}}}
  2:  optional list<i64>              ids;
  @validate.String{"min_length": 1, "max_length": 8, "pattern": "^[a-z_]+$"}
  3:  optional string                 query;
  @validate.String{"format": validate.Format.Email}
  4:  optional string                 email;
  @validate.Number{"minimum": 0.5, "maximum": 1234567.89, "multiple_of": 0.01}
  5:  optional double                 score;
  @validate.String{"allowed": ["asc", "desc"]}
  6:  optional string                 order = "asc";
  7:  optional Owner                  owner;
  @validate.List{"min_items": 1}
  8:  optional list<Owner>            owners;
  @validate.Map{
    "max_entries": 2,
    "keys": {"str": {"min_length": 2}},
    "values": {"items": {"min_items": 1, "items": {"enumeration": {"allowed": [Type.Company]}}}}
  }
  9:  optional map<string, list<Type>> labels;
  @validate.List{"unique": true, "items": {"str": {"format": validate.Format.Hostname}}}
  10: optional set<string>            hosts;
  @validate.List{"unique": true}
  11: optional list<string>           tags;
  12: required Owner                  creator;
  13: optional map<i64, Owner>        owners_by_id;
}

union Target {
  @validate.Integer{"minimum": 1}
  1: i64    id;
  @validate.String{"format": validate.Format.UUID}
  2: string uuid;
}

struct Node {
  @validate.Integer{"minimum": 0}
  1: required i64        value;
  2: optional Node       child;
  3: optional list<Node> children;
}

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
  1: optional list<Owner> owners;
}
