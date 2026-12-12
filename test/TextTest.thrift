// Types exercising the text codecs of the libraries, see
// types/annotation/text.thrift. The types with invalid annotations are
// declared in TextInvalidTest.thrift.

include "types/annotation/text.thrift"

namespace * texttest

enum Type {
  @text.Name{"value": "company", "accepted": ["Company", "Type_Company"]}
  Company     = 0,
  @text.Name{"value": "team", "accepted": ["Team", "Type_Team"]}
  Team        = 1,
  PaypalAPI   = 2,
  @text.Name{"value": "gmail"}
  GoogleOAuth = 3,
}

@text.EnumFormat{
  "format": text.Case.KebabCase,
  "trim_prefixes": ["Media"],
  "trim_suffixes": ["Short"]
}
enum MediaType {
  MediaInstagram    = 0,
  MediaYoutubeShort = 1,
  @text.Name{"value": "tt"}
  MediaTiktok       = 2,
}

enum Plain {
  FooBar = 0,
}

@text.Format{"pattern": "{type}:{entity_id}"}
struct Ownership {
  1: required Type type;
  2: required i64  entity_id;
}

@text.Format{"pattern": "{media}/{name}@{{{shard}}}"}
struct Handle {
  1: required MediaType media;
  2: required string    name;
  3:          i16       shard;
}

struct Unannotated {
  1: required i64 id;
}

@text.Format{"pattern": "{owner}/{label}"}
struct Labeled {
  1: required Ownership owner;
  2: required string    label;
}

@text.Format{"pattern": "<{inner}>"}
struct Wrapped {
  1: required Labeled inner;
}

@text.Format{"pattern": "{media}:{id}"}
struct WithHandle {
  1: required MediaType media;
  2: required i64       id;
  3: optional string    handle;
}

@text.Format{"pattern": "{id}"}
struct Node {
  1: required i64  id;
  2: optional Node child;
}
