#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements. See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership. The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License. You may obtain a copy of the License at
#
#   http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied. See the License for the
# specific language governing permissions and limitations
# under the License.
#

include "TypedefFieldTest.thrift"

enum Kind {
  FIRST = 1
  SECOND = 2
}

typedef i64 ID
typedef Kind AliasedKind

struct Values {
  1: optional bool a_bool
  2: optional i8 an_i8
  3: optional i16 an_i16
  4: optional i32 an_i32
  5: optional i64 an_i64
  6: optional double a_double
  7: optional string a_string
  8: optional binary a_binary
  9: optional Kind an_enum
  10: optional TypedefFieldTest.Details an_included_enum
  11: optional ID a_typedef
  12: optional AliasedKind an_enum_typedef
}

struct DefaultValues {
  1: optional bool a_bool = true
  2: optional i8 an_i8 = 1
  3: optional i16 an_i16 = 1
  4: optional i32 an_i32 = 1
  5: optional i64 an_i64 = 1
  6: optional double a_double = 1.5
  7: optional string a_string = "default"
  8: optional binary a_binary = "default"
  9: optional Kind an_enum = Kind.FIRST
  10: optional ID a_typedef = 1
}

struct RequiredValues {
  1: required bool a_bool
  2: required i8 an_i8
  3: required Kind an_enum
  4: required ID a_typedef
}

const Values VALUES = {
  "a_bool": false,
  "an_i8": 8,
  "an_i16": 16,
  "an_i32": 32,
  "an_i64": 64,
  "a_double": 2.5,
  "a_string": "foo",
  "a_binary": "bar",
  "an_enum": Kind.SECOND,
  "an_included_enum": TypedefFieldTest.Details.StateOnly,
  "a_typedef": 42,
  "an_enum_typedef": Kind.SECOND,
}

const DefaultValues OVERRIDDEN_DEFAULTS = {
  "a_bool": false,
  "an_i8": 8,
  "an_i16": 16,
  "an_i32": 32,
  "an_i64": 64,
  "a_double": 2.5,
  "a_string": "foo",
  "a_binary": "bar",
  "an_enum": Kind.SECOND,
  "a_typedef": 42,
}

const RequiredValues REQUIRED_VALUES = {
  "a_bool": true,
  "an_i8": 8,
  "an_enum": Kind.SECOND,
  "a_typedef": 42,
}

@Values{"an_i8": 8, "an_enum": Kind.SECOND}
@DefaultValues{"a_bool": false}
struct Annotated {}
