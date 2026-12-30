/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements. See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership. The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License. You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package tests

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/upfluence/thrift/lib/go/test/gen/constantfieldstest"
	"github.com/upfluence/thrift/lib/go/test/gen/typedeffieldtest"
	"github.com/upfluence/thrift/lib/go/thrift"
)

func TestConstantFields(t *testing.T) {
	var (
		aliasedKind = constantfieldstest.AliasedKind(constantfieldstest.Kind_SECOND)
		annotations = (&constantfieldstest.Annotated{}).StructDefinition().StructuredAnnotations
	)

	for _, tt := range []struct {
		name string
		have any
		want any
	}{
		{
			name: "optional fields",
			have: constantfieldstest.VALUES,
			want: &constantfieldstest.Values{
				ABool:          thrift.BoolPtr(false),
				AnI8:           thrift.Int8Ptr(8),
				AnI16:          thrift.Int16Ptr(16),
				AnI32:          thrift.Int32Ptr(32),
				AnI64:          thrift.Int64Ptr(64),
				ADouble:        thrift.Float64Ptr(2.5),
				AString:        thrift.StringPtr("foo"),
				ABinary:        []byte("bar"),
				AnEnum:         constantfieldstest.KindPtr(constantfieldstest.Kind_SECOND),
				AnIncludedEnum: typedeffieldtest.DetailsPtr(typedeffieldtest.Details_StateOnly),
				ATypedef:       constantfieldstest.IDPtr(42),
				AnEnumTypedef:  &aliasedKind,
			},
		},
		{
			name: "optional fields with a default value",
			have: constantfieldstest.OVERRIDDEN_DEFAULTS,
			want: &constantfieldstest.DefaultValues{
				AnI8:     8,
				AnI16:    16,
				AnI32:    32,
				AnI64:    64,
				ADouble:  2.5,
				AString:  "foo",
				ABinary:  []byte("bar"),
				AnEnum:   constantfieldstest.Kind_SECOND,
				ATypedef: 42,
			},
		},
		{
			name: "required fields",
			have: constantfieldstest.REQUIRED_VALUES,
			want: &constantfieldstest.RequiredValues{
				ABool:    true,
				AnI8:     8,
				AnEnum:   constantfieldstest.Kind_SECOND,
				ATypedef: 42,
			},
		},
		{
			name: "annotations",
			have: annotations,
			want: []thrift.RegistrableStruct{
				&constantfieldstest.Values{
					AnI8:   thrift.Int8Ptr(8),
					AnEnum: constantfieldstest.KindPtr(constantfieldstest.Kind_SECOND),
				},
				&constantfieldstest.DefaultValues{},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.have)
		})
	}
}
