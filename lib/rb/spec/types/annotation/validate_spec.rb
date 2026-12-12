require 'spec_helper'
require 'json'

# The cases are shared with the go library.
VALIDATE_CASES = JSON.parse(File.read(File.expand_path('../../../../../test/ValidateTestCases.json', __dir__)))

describe Thrift::Types::Annotation::Validate do
  validate = Thrift::Types::Annotation::Validate

  kinds = {
    'string'  => :string,
    'binary'  => :binary,
    'bool'    => :bool,
    'integer' => :integer,
    'double'  => :number,
    'enum'    => :enum,
    'list'    => :list,
    'set'     => :set,
    'map'     => :map,
    'struct'  => :struct
  }

  enums = VALIDATE_CASES['enums'].to_h do |e|
    [e['name'], { name: e['name'], values: e['values'].to_h { |v| [v['value'], v['name']] } }]
  end

  def build_type(kinds, enums, type)
    return nil if type.nil?

    {
      kind:  kinds.fetch(type['kind']),
      enum:  enums[type['enum']],
      elem:  build_type(kinds, enums, type['elem']),
      key:   build_type(kinds, enums, type['key']),
      value: build_type(kinds, enums, type['value'])
    }.compact
  end

  # Builds an instance of klass, a rule struct, from its JSON, the formats
  # being named.
  def build_rule(klass, hash)
    fields = klass::FIELDS.values.to_h { |f| [f[:name], f] }
    attrs = hash.to_h { |k, v| [k, build_rule_value(fields.fetch(k), v)] }

    return klass.new(attrs) unless klass < Thrift::Union

    skip 'a ruby union holds a single field' if attrs.length > 1

    attrs.empty? ? klass.new : klass.new(attrs)
  end

  def build_rule_value(field, value)
    if field[:class]
      build_rule(field[:class], value)
    elsif field[:enum_class] && value.is_a?(String)
      field[:enum_class].const_get(value)
    elsif field[:type] == Thrift::Types::DOUBLE
      value.to_f
    else
      value
    end
  end

  def build_value(type, value)
    case type[:kind]
    when :number then value.to_f
    when :list then value.map { |e| build_value(type[:elem], e) }
    when :set then Set.new(value.map { |e| build_value(type[:elem], e) })
    when :map then value.to_h { |k, v| [build_value(type[:key], k), build_value(type[:value], v)] }
    else value
    end
  end

  def annotation(validate, rule)
    build_rule(validate::Rule, rule).get_value
  end

  def violations(checker, value)
    checker.check(value).map { |v| { 'path' => v.path, 'rule' => v.rule } }
  end

  describe 'patterns' do
    VALIDATE_CASES['patterns'].each do |c|
      it "handles #{c['pattern'].inspect}" do
        rule = { 'str' => { 'pattern' => c['pattern'] } }

        if c['error']
          annotations = [annotation(validate, rule)]
          error = validate::InvalidDefinitionError

          expect { validate.compile_field(annotations, { kind: :string }) }.to raise_error(error)

          next
        end

        checker = validate.compile_field([annotation(validate, rule)], { kind: :string })

        c['matches'].each { |s| expect(violations(checker, s)).to eq([]), s.inspect }
        c['rejects'].each do |s|
          expect(violations(checker, s)).to eq([{ 'path' => '', 'rule' => 'str.pattern' }]), s.inspect
        end
      end
    end
  end

  describe 'formats' do
    VALIDATE_CASES['formats'].each do |c|
      it "checks #{c['format']}" do
        rule = { 'str' => { 'format' => c['format'] } }
        checker = validate.compile_field([annotation(validate, rule)], { kind: :string })

        c['valid'].each { |s| expect(violations(checker, s)).to eq([]), s.inspect }
        c['invalid'].each do |s|
          expect(violations(checker, s)).to eq([{ 'path' => '', 'rule' => 'str.format' }]), s.inspect
        end
      end
    end
  end

  describe 'rules' do
    VALIDATE_CASES['rules'].each do |c|
      it c['name'] do
        type = build_type(kinds, enums, c['type'])

        if c['error']
          annotations = [annotation(validate, c['rule'])]

          expect { validate.compile_field(annotations, type) }.to raise_error(validate::InvalidDefinitionError)

          next
        end

        checker = validate.compile_field([annotation(validate, c['rule'])], type)

        c['checks'].each do |check|
          expect(violations(checker, build_value(type, check['have']))).to eq(check['want']), check['have'].inspect
        end
      end
    end
  end

  describe '.compile_field' do
    it 'returns nil without rule' do
      expect(validate.compile_field([], { kind: :integer })).to be_nil
    end

    it 'rejects two rules' do
      annotations = [validate::Integer.new, validate::Integer.new]
      error = validate::InvalidDefinitionError

      expect { validate.compile_field(annotations, { kind: :integer }) }.to raise_error(error)
    end

    it 'rejects a Rule annotation' do
      annotations = [validate::Rule.new(integer: validate::Integer.new)]
      error = validate::InvalidDefinitionError

      expect { validate.compile_field(annotations, { kind: :integer }) }.to raise_error(error)
    end

    it 'reports unexpected values' do
      checker = validate.compile_field([validate::Integer.new], { kind: :integer })

      want = validate::Violation.new(path: '', rule: 'integer', message: 'unexpected String value')

      expect(checker.check('1')).to eq([want])
    end

    it 'locates the violations from the given path' do
      rule = validate::List.new(items: validate::Rule.new(integer: validate::Integer.new(minimum: 1)))
      checker = validate.compile_field([rule], { kind: :list, elem: { kind: :integer } })

      want = validate::Violation.new(
        path:    'ids[1]',
        rule:    'items.items.integer.minimum',
        message: 'must be greater than or equal to 1'
      )

      expect(checker.check([1, 0], 'ids')).to eq([want])
    end
  end
end
