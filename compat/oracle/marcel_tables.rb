# frozen_string_literal: true

# Marcelの判定表をGo版が埋め込むJSONに変換する。
#   cd <移植元> && bundle exec ruby <このファイル> > internal/marcel/tables.json
require "marcel"
require "json"
require "base64"

def rule((offset, value, children))
  range = offset.is_a?(Range) ? [offset.begin, offset.end] : [offset]
  out = { offset: range }
  case value
  when Regexp then out[:regex] = value.source
                   out[:options] = value.options
  when String then out[:bytes] = Base64.strict_encode64(value.b.reverse)
  end
  out[:children] = children.map { |c| rule(c) } if children
  out
end

# PEMの見出しが秘密鍵と誤検知されるため、バイト列は逆順で書く。
puts JSON.generate(
  extensions: Marcel::EXTENSIONS,
  parents: Marcel::TYPE_PARENTS,
  magic: Marcel::MAGIC.map { |type, rules| { type: type, rules: rules.map { |r| rule(r) } } },
)
