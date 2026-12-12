require 'spec_helper'
require 'validatetest/validate_test_types'
require 'validateinvalidtest/validate_invalid_test_types'

# Exercises the validator through code generated from test/ValidateTest.thrift
# and test/ValidateInvalidTest.thrift.
describe Thrift::Types::Annotation::Validate do
  validate = Thrift::Types::Annotation::Validate
  vt = Validatetest

  def valid_request(vt)
    vt::ListCampaignsRequest.new(
      per_page:     10,
      ids:          [1, 2],
      query:        'foo_bar',
      email:        'bob@example.com',
      score:        12.34,
      owner:        vt::Owner.new(type: vt::Type::Team, id: 1),
      owners:       [vt::Owner.new(type: vt::Type::Company, id: 2)],
      labels:       { 'ab' => [vt::Type::Company] },
      hosts:        Set.new(['example.com']),
      tags:         %w[a b],
      creator:      vt::Owner.new(type: vt::Type::Company, id: 3),
      owners_by_id: { 3 => vt::Owner.new(type: vt::Type::Company, id: 3) }
    )
  end

  def violations(validate, obj)
    validate.validate(obj).map { |v| [v.path, v.rule] }
  end

  describe '.validate' do
    it 'accepts a valid struct' do
      expect(violations(validate, valid_request(vt))).to eq([])
    end

    it 'skips the unset fields' do
      expect(violations(validate, vt::ListCampaignsRequest.new)).to eq([])
    end

    it 'accepts nil' do
      expect(validate.validate(nil)).to eq([])
    end

    it 'reports every violation in field order' do
      req = vt::ListCampaignsRequest.new(
        per_page:     0,
        ids:          [1, 0],
        query:        'AB',
        email:        'bob',
        score:        0.505,
        order:        'up',
        owner:        vt::Owner.new(type: vt::Type::Legacy, id: 0),
        owners:       [vt::Owner.new(type: 7, id: 1)],
        labels:       { 'a' => [vt::Type::Team], 'bb' => [] },
        hosts:        Set.new(['example.com', '-x']),
        tags:         %w[a a],
        creator:      vt::Owner.new(type: vt::Type::Company, id: 0),
        owners_by_id: { 5 => vt::Owner.new(type: vt::Type::Company, id: -1) }
      )

      expect(violations(validate, req)).to eq(
        [
          ['per_page', 'integer.minimum'],
          ['ids[1]', 'items.items.integer.minimum'],
          ['query', 'str.pattern'],
          ['email', 'str.format'],
          ['score', 'number.multiple_of'],
          ['order', 'str.allowed'],
          ['owner.type', 'enumeration.forbidden'],
          ['owner.id', 'integer.minimum'],
          ['owners[0].type', 'enumeration.defined_only'],
          ['labels["a"]', 'entries.keys.str.min_length'],
          ['labels["a"][0]', 'entries.values.items.items.enumeration.allowed'],
          ['labels["bb"]', 'entries.values.items.min_items'],
          ['hosts[1]', 'items.items.str.format'],
          ['tags', 'items.unique'],
          ['creator.id', 'integer.minimum'],
          ['owners_by_id[5].id', 'integer.minimum']
        ]
      )
    end

    it 'validates a set but empty list' do
      req = vt::ListCampaignsRequest.new(owners: [])

      expect(violations(validate, req)).to eq([['owners', 'items.min_items']])
    end

    it 'validates the set field of a union' do
      expect(violations(validate, vt::Target.new(id: 0))).to eq([['id', 'integer.minimum']])
      expect(violations(validate, vt::Target.new(uuid: 'x'))).to eq([['uuid', 'str.format']])
    end

    it 'validates the recursive structs' do
      node = vt::Node.new(
        value: -1,
        child: vt::Node.new(value: 0, children: [vt::Node.new(value: 1), vt::Node.new(value: -3)])
      )

      expect(violations(validate, node)).to eq(
        [['value', 'integer.minimum'], ['child.children[1].value', 'integer.minimum']]
      )
    end

    it 'validates the structs nested next to structs holding no rule' do
      wrapper = vt::Wrapper.new(
        plain:  vt::Plain.new(id: 1),
        plains: [vt::Plain.new(id: 2)],
        owners: { 'a' => vt::Owner.new(type: vt::Type::Team, id: 0) }
      )

      expect(violations(validate, wrapper)).to eq([['owners["a"].id', 'integer.minimum']])
    end

    it 'walks only the nested structs holding a rule' do
      expect(validate.struct_validator(vt::Wrapper).fields.map(&:name)).to eq(['owners'])
      expect(validate.struct_validator(vt::Plain).fields).to be_empty
    end

    it 'rejects the objects that are not structs' do
      expect { validate.validate('a') }.to raise_error(validate::InvalidDefinitionError)
    end
  end

  describe '.validate!' do
    it 'returns a valid struct' do
      req = valid_request(vt)

      expect(validate.validate!(req)).to be(req)
    end

    it 'raises the violations' do
      expect { validate.validate!(vt::Target.new(id: 0)) }.to raise_error(
        validate::ValidationError,
        'validate: invalid value: id: must be greater than or equal to 1'
      ) { |e| expect(e.violations.map(&:rule)).to eq(['integer.minimum']) }
    end
  end

  describe '.check_definition' do
    [
      Validatetest::ListCampaignsRequest,
      Validatetest::Node,
      Validatetest::Target
    ].each do |klass|
      it "accepts #{klass}" do
        expect(validate.check_definition(klass)).to be_nil
      end
    end

    [
      Validateinvalidtest::Mismatch,
      Validateinvalidtest::Twice,
      Validateinvalidtest::NestedMismatch,
      Validateinvalidtest::UniqueStructs
    ].each do |klass|
      it "rejects #{klass}" do
        expect { validate.check_definition(klass) }.to raise_error(validate::InvalidDefinitionError)
        expect { validate.validate(klass.new) }.to raise_error(validate::InvalidDefinitionError)
      end
    end
  end
end
