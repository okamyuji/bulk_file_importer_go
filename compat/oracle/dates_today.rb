# frozen_string_literal: true

# Date.parseが今日の日付で補う部分の正解を、時計をずらして1日ぶん書き出す。
# Date.parseはC実装が直接時計を読むため、Ruby側の差し替えでは日付を変えられない。
#   faketime '2026-12-16 12:00:00' ruby dates_today.rb >> dates_today.jsonl
require "date"
require "json"

words = %w[sun mon tue wed thu fri sat W05 W05-3 -w-3 5 31 366 jan 10:20] + ["mon W05", "sun W05", "sat 2026-W05", "jan 5", "sun 5", "1 10:20", "'24"]
words.each do |s|
  ok = begin
    Date.parse(s).to_s
  rescue Date::Error
    nil
  end
  puts JSON.generate({ in: s, today: Date.today.to_s }.merge(ok ? { ok: ok } : { error: "invalid date" }))
end
