require 'spec_helper'
require 'texttest/text_test_types'
require 'textinvalidtest/text_invalid_test_types'
require 'textincludetest/text_include_test_types'

# Exercises the text codec through code generated from test/TextTest.thrift,
# test/TextInvalidTest.thrift and test/TextIncludeTest.thrift.
describe Thrift::Types::Annotation::Text do
  text = Thrift::Types::Annotation::Text
  tt = Texttest
  ti = Textinvalidtest
  tn = Textincludetest

  describe '.dump' do
    shared_examples 'a dumped struct' do |obj, want|
      it "dumps #{obj.inspect}" do
        expect(text.dump(obj)).to eq(want)
      end
    end

    shared_examples 'a struct without text form' do |obj, error|
      it "rejects #{obj.inspect}" do
        expect { text.dump(obj) }.to raise_error(error)
      end
    end

    it_behaves_like 'a dumped struct', tt::Ownership.new(type: tt::Type::PaypalAPI, entity_id: 42), 'paypal_api:42'
    it_behaves_like 'a dumped struct',
                    tt::Handle.new(media: tt::MediaType::MediaYoutubeShort, name: 'bob', shard: -3),
                    'youtube/bob@{-3}'

    it_behaves_like 'a struct without text form',
                    tt::Handle.new(media: 0, name: 'a@{b', shard: 0),
                    text::InvalidValueError
    it_behaves_like 'a struct without text form', tt::Ownership.new(type: 42, entity_id: 1), text::InvalidValueError
    it_behaves_like 'a struct without text form', tt::Ownership.new(type: 0, entity_id: '1'), text::InvalidValueError
    it_behaves_like 'a struct without text form', tt::Ownership.new(type: 0), text::InvalidValueError
    it_behaves_like 'a struct without text form', tt::Unannotated.new(id: 1), text::InvalidDefinitionError

    it 'raises argument errors' do
      expect { text.dump(tt::Unannotated.new(id: 1)) }.to raise_error(ArgumentError)
    end
  end

  describe '.load' do
    shared_examples 'a loaded struct' do |have, want|
      it "loads #{have.inspect}" do
        expect(text.load(want.class, have)).to eq(want)
      end
    end

    shared_examples 'an invalid text' do |klass, have, error|
      it "rejects #{have.inspect}" do
        expect { text.load(klass, have) }.to raise_error(error)
      end
    end

    it_behaves_like 'a loaded struct', 'gmail:7', tt::Ownership.new(type: tt::Type::GoogleOAuth, entity_id: 7)
    it_behaves_like 'a loaded struct', 'Type_Team:-1', tt::Ownership.new(type: tt::Type::Team, entity_id: -1)
    it_behaves_like 'a loaded struct',
                    'tt/x@{2}',
                    tt::Handle.new(media: tt::MediaType::MediaTiktok, name: 'x', shard: 2)

    it_behaves_like 'an invalid text', tt::Ownership, 'nope:1', text::InvalidFormatError
    it_behaves_like 'an invalid text', tt::Ownership, 'team:1.5', text::InvalidFormatError
    it_behaves_like 'an invalid text', tt::Ownership, 'team', text::InvalidFormatError
    it_behaves_like 'an invalid text', tt::Ownership, nil, text::InvalidFormatError
    it_behaves_like 'an invalid text', tt::Unannotated, '1', text::InvalidDefinitionError
  end

  describe 'enums' do
    it 'dumps and loads values' do
      expect(text.dump_enum(tt::MediaType, tt::MediaType::MediaInstagram)).to eq('instagram')
      expect(text.load_enum(tt::MediaType, 'tt')).to eq(tt::MediaType::MediaTiktok)
      expect(text.dump_enum(tt::Plain, tt::Plain::FooBar)).to eq('foo_bar')
    end

    it 'rejects the thrift names unless listed as accepted' do
      expect { text.load_enum(tt::MediaType, 'MediaTiktok') }.to raise_error(text::InvalidFormatError)
      expect(text.load_enum(tt::Type, 'Type_Company')).to eq(tt::Type::Company)
    end
  end

  describe '.validate' do
    shared_examples 'a valid type' do |type|
      it "accepts #{type}" do
        expect(text.validate(type)).to be_nil
      end
    end

    shared_examples 'an invalid type' do |type|
      it "rejects #{type}" do
        expect { text.validate(type) }.to raise_error(text::InvalidDefinitionError)
      end
    end

    [tt::Handle, tt::Ownership, tt::Type, tt::Plain].each { |t| it_behaves_like 'a valid type', t }

    [tt::Unannotated, ti::OptionalField, ti::Union, ti::SeparatorConflict, String, Comparable].each do |t|
      it_behaves_like 'an invalid type', t
    end
  end

  describe text::JSONSerializable do
    let(:klass) { Class.new(tt::Ownership) { include Thrift::Types::Annotation::Text::JSONSerializable } }
    let(:owner) { klass.new(type: tt::Type::Team, entity_id: 3) }

    it 'renders the text form in as_json' do
      expect(owner.as_json).to eq('team:3')
    end

    it 'renders the text form in to_json' do
      expect(JSON.generate(owner: owner)).to eq('{"owner":"team:3"}')
    end

    it 'leaves the structs without the module unchanged' do
      expect(tt::Ownership.ancestors).not_to include(text::JSONSerializable)
    end

    it 'raises when the struct has no text form' do
      expect { klass.new(type: tt::Type::Team).to_json }.to raise_error(text::InvalidValueError)
    end
  end

  describe 'nested structs' do
    let(:labeled) { tt::Labeled.new(owner: tt::Ownership.new(type: tt::Type::Team, entity_id: 3), label: 'a/b') }

    it 'embeds the text form of the nested struct' do
      expect(text.dump(labeled)).to eq('team:3/a/b')
      expect(text.dump(tt::Wrapped.new(inner: labeled))).to eq('<team:3/a/b>')
    end

    it 'builds the nested structs' do
      owner = tt::Ownership.new(type: tt::Type::Company, entity_id: 7)

      expect(text.load(tt::Wrapped, '<Type_Company:7/a:b>')).to eq(
        tt::Wrapped.new(inner: tt::Labeled.new(owner: owner, label: 'a:b'))
      )
    end

    it 'rejects a missing nested struct' do
      expect { text.dump(tt::Labeled.new(label: 'x')) }.to raise_error(text::InvalidValueError)
    end

    [ti::NestedUnannotated, ti::Loop].each do |klass|
      it "rejects #{klass}" do
        expect { text.validate(klass) }.to raise_error(text::InvalidDefinitionError)
      end
    end
  end

  describe 'omitted optional fields' do
    it 'drops them' do
      expect(text.dump(tt::WithHandle.new(media: tt::MediaType::MediaTiktok, id: 2, handle: 'bob'))).to eq('tt:2')
      expect(text.load(tt::WithHandle, 'youtube:3')).to eq(
        tt::WithHandle.new(media: tt::MediaType::MediaYoutubeShort, id: 3)
      )
      expect(text.load(tt::Node, '4')).to eq(tt::Node.new(id: 4))
    end
  end

  describe 'typedefs' do
    let(:typed) { tn::Typed.new(kind: tt::Type::Team, id: 4, label: 'a#b') }

    it 'encodes the typedef of an enum as the enum' do
      expect(text.dump(typed)).to eq('team#4#a#b')
      expect(text.load(tn::Typed, 'Team#4#a#b')).to eq(typed)
    end

    it 'rejects an unknown enum value' do
      expect { text.dump(tn::Typed.new(kind: 42, id: 4, label: 'a')) }.to raise_error(text::InvalidValueError)
    end

    it 'rejects an unknown enum text' do
      expect { text.load(tn::Typed, 'nope#1#a') }.to raise_error(text::InvalidFormatError)
    end
  end

  describe 'structs of another program' do
    let(:remote) do
      tn::Remote.new(
        wrapped: tt::Wrapped.new(
          inner: tt::Labeled.new(owner: tt::Ownership.new(type: tt::Type::Company, entity_id: 1), label: 'x/y')
        ),
        handle:  tt::Handle.new(media: tt::MediaType::MediaTiktok, name: 'alice', shard: 2)
      )
    end

    it 'embeds their text forms' do
      expect(text.dump(remote)).to eq('<company:1/x/y>|tt/alice@{2}')
      expect(text.load(tn::Remote, '<company:1/x/y>|tt/alice@{2}')).to eq(remote)
    end

    it 'rejects an overflowing integer' do
      expect { text.load(tn::Remote, '<company:1/x/y>|tt/alice@{40000}') }.to raise_error(text::InvalidFormatError)
    end

    it 'rejects a missing nested struct' do
      expect { text.dump(tn::Remote.new(wrapped: tt::Wrapped.new)) }.to raise_error(text::InvalidValueError)
    end
  end

  describe 'pattern without field' do
    it 'encodes the literal' do
      expect(text.dump(tn::Constant.new(id: 1))).to eq('constant')
      expect(text.load(tn::Constant, 'constant')).to eq(tn::Constant.new)
      expect { text.load(tn::Constant, 'constant!') }.to raise_error(text::InvalidFormatError)
    end
  end
end
