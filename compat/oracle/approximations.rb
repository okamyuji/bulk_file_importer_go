# frozen_string_literal: true

# ASCII以外の文字をファイル名の代替表記へ置き換える表を書き出す。
#   ruby <このファイル> > internal/railsfmt/approximations.json
require "i18n"
require "json"
puts JSON.generate(I18n::Backend::Transliterator::HashTransliterator::DEFAULT_APPROXIMATIONS)
