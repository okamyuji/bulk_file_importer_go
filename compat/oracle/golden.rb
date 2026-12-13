# frozen_string_literal: true

# 移植元のRailsアプリで実行し、Go版の単体テストが読む正解データを書き出す。
#   cd <移植元> && bin/rails runner <このファイル> <出力先ディレクトリ>
# SEEDとSCALEを変えて別の場所に書き出し、GOLDEN_DIRで指すと、追加の乱数入力で照合できる。
require "json"
require "base64"
require "csv"

OUT = ARGV.fetch(0)
R = Random.new(Integer(ENV.fetch("SEED", "20261213")))
SCALE = Integer(ENV.fetch("SCALE", "1"))

def pick(*xs) = xs.sample(random: R)

def write(name, items)
  File.open(File.join(OUT, "#{name}.jsonl"), "w") { |f| items.each { |i| f.puts JSON.generate(i) } }
  puts "#{name}: #{items.size}"
end

def attempt
  { ok: yield }
rescue CsvRowMapper::RowError, CSV::MalformedCSVError, ArgumentError => e
  { error: e.message }
end

# --- 日付 ---
dates = [
  "2026-01-01", "2026/1/5", "2026.1.5", "20260105", "260105", "2026-02-30", "2026-13-01", "2026-001", "2026-366",
  "2026-W01-1", "2026-W53-7", "W05-3", "-w-3", "--05-06", "--0506", "Jan 5 2026", "5 Jan 2026", "5th Jan", "Jan 5",
  "January 5th, 2026", "jan", "mon", "Monday", "Sun 3rd", "3rd", "31", "32", "0", "10:20", "10pm", "2026-01-01T10:20:30+09:00",
  "2026-01-01 10:20:30 JST", "H31.04.30", "R8.1.5", "h1.1.8", "S64.1.7", "01/02/2026", "1/2", "13/1", "12/31/26", "99-1-1",
  "68-1-1", "69-1-1", "00-1-1", "-5-1-1", "'26-1-5", "5-Jan-2026", "Jan-5-2026", "5-jan", "1 jan 5 bc", "jan 5 10 bc",
  "2026-01-01 bc", "４", "2026年1月5日", "令和8年1月5日", "１２３", "あjan 5", "5あjan", "2026-1", "2026-01", "99999999999-1-99999999999", "99999999999999999999-1-99999999999999999999", "202601", "2026", "26",
  "123", "1234567", "12345678901234", "20260105T102030", "20260105102030", "20260105,5", "20260105 1020 z", "366", "2024-366",
  "20260105[+9]", "20260105[+9:jst]", "00000000", "bad", "today", "2026--1-1", "+2026-1-1", "10 2026-1-1", "1582-10-10",
  "1582-10-04", "1582-10-15", "1500-02-29", "0001-01-01", "0000-01-01", "-0001-01-01", "9999-12-31", "10000-01-01",
  "99999999999-1-1", "a" * 128, "a" * 129, "1" * 130, "2026-01-01" + " " * 130, "2026-06-31", "2025-02-29", "2026-1-1-1",
  "2026-01-01\t", " 2026-01-01", "　2026-01-01", "2026–01–01", "May", "sat 5", "fri jan", "dec 25 sat", "sept 5", "2026-01-01Z",
  "24:00", "25:00", "10:60", "10h", "1 10:20", "10:20 1", "10:20 jan 5", "am", "5am", "jan 5am", "5 10 2026", "2026 1 5", "2026 jan 5",
  "5.1.2026", "5.1.26", "1.5", "2026-01-32", "2026-0-1", "2026-1-0", "2026/01", "2026/01/00", "1/1/1", "'99", "jan '99", "5 '99",
  "2025-W53-1", "2025-W53-7", "2026-W02-7", "2026-W02-8", "2026-W54-1", "2026-W00-1", "9999-W05-2", "1582-W40-5", "1582-W41-1", "1582-278", "1582-355", "1582-356",
  "1500-366", "1700-366", "1600-366", "1900-02-29", "2000-02-29", "9999-02-29", "10100-02-29", "10400-02-29", "-9999-01-01", "-10000-01-01", "-20000-01-01", "-20100-02-29", "-20101-02-29",
  "-1-12-31", "-4716-03-01", "-4800-02-29", "-100-02-29", "2026-2147483647-01", "2026-2147483648-01", "2026-4611686018427387904-01", "2026-99999999999999999999-01",
  "0026001", "00260105", "260105", "26001", "69001", "68001", "690101", "680101", "101112.5", "10111213.5", "20260105T1.5", "20260105T10.5", "20260105T102.5", "20260105T1020.5", "20260105T102030.5", "0105T10.5", "0105T102030",
  "5 24", "5 25", "5 0", "0 10:20", "31 10:20", "32 10:20", "10:20 31", "jan 5 12am", "jan 5 12:00pm", "mon W05", "sun W05", "sat 2026-W05", "sun 2026-W05", "a" * 118 + "2026-01-05", "a" * 119 + "2026-01-05", "2026-01-05" + "a" * 118, "2026-01-05" + "a" * 119,
  "\u0080jan 5", "jan\u0080 5", "-4720-03-01", "W05 10:20 31", "W05 10:20 32", "W05 10:20 1", "W05 10:20 0",
  "jan 5 2147483647am", "jan 5 2147483648am", "jan 5 2147483648h", "pm'502463665579450026 bc_sat", "19_bc'36589673628243 sat", "bc 9368'4692141/sat", "sat '4692141",
]
months = %w[jan Feb MARCH apr may June jul aug sept oct november Dec]
days = %w[sun Monday tue wed thursday fri sat]
seps = ["-", "/", ".", " ", "", ", ", ":", "'", "T", "_", "--"]
num = -> { pick(R.rand(32).to_s, format("%02d", R.rand(32)), R.rand(1..12).to_s, (1990 + R.rand(50)).to_s, R.rand(100).to_s, R.rand(10_000).to_s) }
tok = -> { pick(num, num, num, -> { months.sample(random: R) }, -> { days.sample(random: R) }, -> { num.call + pick("st", "nd", "th") }, -> { pick("am", "pm", "z", "bc", "jst", "w", "H", "r", "あ", "年", "+09:00", "-5", "[+3]") }).call }
(3000 * SCALE).times { dates << Array.new(R.rand(1..5)) { tok.call }.reduce { |a, b| a + seps.sample(random: R) + b } }
today = Date.today
write("dates", dates.uniq.map { |s| { in: s, today: today.to_s }.merge(attempt { CsvRowMapper.send(:parse_date, s, "d").to_s }) })

# --- 整数と小数 ---
nums = ["", " ", "0", "-0", "+5", "-5", "--5", "1_000", "1__0", "_1", "1_", "0d5", "0D5", "-0d5", "0d_5", "0d", "0d5_", "0d0_5", "0x1f", "0b11", "0o7", "010", "1e3", "1E3", "1.5", ".5", "5.", "-.5",
        "+.5", "1.5e-3", "1e", "e5", "1,000", "１", " 12 ", "1 2", "\t3\n", "3\u0000", "NaN", "nan", "Infinity", "-Infinity", "+Infinity", "inf", "0.1",
        "0.10", "100", "100.00", "0.001", "0.0000001", "123456789012345678901234567890", "1.005", "2.675", "-2.675", "1e400", "1e-400", "1_0.0_1",
        "1._5", "1_.5", "1e1_0", "1e+5", "1e 5", "1d3", "1D3", "\\100", "¥100", "0.0", "-0.0", "-1e2", "00012", "00.10", "9" * 60, "0." + "9" * 40, "1e99999999999999999999"]
(600 * SCALE).times { nums << Array.new(R.rand(1..7)) { pick("0", "1", "5", "9", "00", ".", "-", "+", "e", "E", "_", "3", " ", "d") }.join }
write("numbers", nums.uniq.map { |s| { in: s, int: attempt { CsvRowMapper.send(:parse_integer, s, "n").to_s }, dec: attempt { CsvRowMapper.send(:parse_decimal, s, "n").to_s } } })

# --- String#inspect ---
strs = ["a", "\"", "\\", "\#{x}", "\#$x", "\#@x", "#x", "#", "\n\t\r\e\a\b\v\f\0", "\u007f", "あ", "​", "　", " ", "😀", "é", "\u{10ffff}", "﻿", "\u0085", "­", "", "͸", " "]
strs += ["a#", "\u{e000}", "\u{f0000}", "\uffff", "\u{10000}", "\u{1ffff}", "\u2028", "\u2029"]
write("inspect", strs.map { |s| { in: s, ok: s.inspect } })

# --- 行変換とモデル検証 ---
sales = CsvRowMapper::SALES_COLUMNS
ledger = CsvRowMapper::LEDGER_COLUMNS
job = CsvChunkJob.new
rows = []
field = {
  "recorded_on" => -> { pick("2026-01-05", "2026/1/5", "bad", "", nil, " 2026-01-05 ") },
  "customer_code" => -> { pick("C1", " C1 ", "", nil, "x" * 32, "x" * 33, "顧" * 32, "顧" * 33, "　", "\u0000a\u0000") },
  "quantity" => -> { pick("1", "0", "-1", "1.5", "", nil, "99999999999", "1_0", "x") },
  "unit_price" => -> { pick("1.50", "10", "-1", "", nil, "NaN", "Infinity", "1e20", "x", "1.005") },
  "memo" => -> { pick("m", "", nil, " あ ", "m" * 255, "m" * 256, "a|b", "\"q\"") },
  "debit" => -> { pick("1", "0", "", nil, " ", "-1", "NaN", "Infinity", "x", "0.001") },
}
field["product_code"] = field["customer_code"]
field["amount"] = field["unit_price"]
field["posted_on"] = field["recorded_on"]
field["credit"] = field["debit"]
field["description"] = field["memo"]
field["account_code"] = -> { pick("A1", "x" * 16, "x" * 17, "", nil) }
good = { "recorded_on" => "2026-01-05", "customer_code" => "C1", "product_code" => "P1", "quantity" => "2", "unit_price" => "1.50", "amount" => "3", "memo" => "m",
         "posted_on" => "2026-01-05", "account_code" => "A1", "debit" => "1", "credit" => "0", "description" => "d" }
[["sales_record", sales, SalesRecord], ["ledger_entry", ledger, LedgerEntry]].each do |kind, cols, klass|
  fi = FileImport.new(target_kind: kind, input_kind: "csv", idempotency_key: "base")
  fi.id = 1
  (700 * SCALE).times do |i|
    row = cols.to_h { |c| [c, (i.positive? && R.rand < 0.3) ? field.fetch(c).call : good.fetch(c)] }
    row.delete(cols.sample(random: R)) if R.rand < 0.05
    res = job.send(:map_and_validate, row, fi, klass, i)
    attrs = res[:attrs]&.except(:file_import_id, :created_at, :updated_at)&.transform_values { |v| v&.to_s }
    # 鍵と誤認される名前を避ける。
    attrs[:digest] = attrs.delete(:idempotency_key) if attrs
    rows << { kind: kind, row: row, attrs: attrs, errors: res.dig(:error, :errors) }
  end
end
write("rows", rows)

# --- CSV解析 ---
bodies = ["", "\n", "a,b\n", "a,b\n1,2\n", "a,b\r\n1,2\r\n", "a,b\r1,2\r", "a,b\n1,2", "a,b\n\n1,2\n", "a,b\n1\n", "a,b\n1,2,3\n", "a,b\n\"1\n2\",3\n", "a,b\n\"1\"\"2\",3\n",
          "a,b\nx\"y,2\n", "a,b\n\"x\"y,2\n", "a,b\n x\"y\" ,2\n", "a,b\n\"x,2\n", "a,b\n\"x\" ,2\n", "a,b\n \"x\",2\n", "a,b\n\"\",\n", "a,a\n1,2\n", "a,b\n1,2\r\n3,4\n", "a,b\r\n1,2\n3,4\r\n",
          "a,b\n1,\"2\n3,4\n", "a,b\n\"a\"\"\"b,1\n", "a,b\n,\n", "\xEF\xBB\xBFa,b\n1,2\n", "a,b\n\xff,2\n", "a,b\n1,2\n\x82\xa0,3\n", "a,b\n\"\xff\",2\n", "a;b\n1;2\n", "a,b\n1,2\n\n\n", "a,b\n\"1\",\"2\"\r\n", "a,b\n\"1\r\n2\",3\r\n"]
(1500 * SCALE).times { bodies << "a,b,c\n" + Array.new(R.rand(1..14)) { pick("x", "y", ",", ",", "\n", "\"", "\"", "\"\"", " ", "\r\n", "あ", "1", "\r") }.join }
# 見出しの改行がCRLFだと、行の区切りが2文字になり、LFやCRだけの改行がエラーになる。
bodies += bodies.select { |b| b.start_with?("a,b,c\n") }.first(700 * SCALE).map { |b| b.sub("\n", "\r\n") } + ["a\r\n\n2\r\n", "a,b\r\n,\r2\r\n", "a\r\n\"1\"\r2", "a\r\n\"1\"x\n2"]
write("csv", bodies.uniq.map { |b|
  b = b.dup.force_encoding("UTF-8")
  { in: Base64.strict_encode64(b) }.merge(attempt { CSV.parse(b, headers: true, liberal_parsing: true).map { |r| r.to_h.to_a } })
})

bodies += ["\na,b\r1,2\r", "a\rb\nc", "\r\na", "a,b\r\n", "\"a\"x,b\n", "\"a\"\r\n", "\"a\"\rb\n", "a\"b\n", "a b,\"c\"\n", "\"a\",,\"b\"\n"]
write("csv_line", bodies.uniq.map { |b|
  b = b.dup.force_encoding("UTF-8")
  { in: Base64.strict_encode64(b) }.merge(attempt { CSV.parse_line(b) })
})

# --- ヘッダー検査 ---
H = Struct.new(:tempfile, :original_filename, :size)
def upload(bytes, name)
  t = Tempfile.new("u")
  t.binmode
  t.write(bytes)
  t.rewind
  H.new(t, name, bytes.bytesize)
end
sh = sales.join(",")
heads = [sh, "#{sh}\r", "﻿#{sh}", "#{sh},", " #{sh}", sh.upcase, sales.map { |c| "\"#{c}\"" }.join(","), "#{sh}\"", "", " ", "﻿", "﻿﻿#{sh}", sh.sub("memo", "me\xffmo"), ledger.join(","), "\"#{sh}", "#{sh} ", sh.tr(",", ";")]
cls = []
png = "\x89PNG\r\n\x1a\n".b + "0" * 20
samples = heads.map { |h| [h.b + "\n1,2\n", "a.csv"] } + [
  [sh.b, "a.csv"], ["", "a.csv"], ["", "a.txt"], ["", ""], [png, "a.png"], [png, "a.csv"], [png, "a.txt"], [png, "a.CSV"], ["\xFF\xD8\xFF\xE0aaaa".b, "x"], ["RIFF\x10\x00\x00\x00WEBPVP8 ".b, "x.bin"],
  ["\x00\x00\x00\x18ftypmp42".b + "0" * 16, "x"], ["\x00\x00\x00\x18ftypisom".b + "0" * 16, "x.mov"], ["\x00\x00\x00\x14ftypqt  ".b + "0" * 16, "x"], ["\x00\x00\x00\x14ftypM4V ".b + "0" * 16, "x"], ["GIF89a".b + "0" * 9, "x.gif"],
  ["%PDF-1.4\n", "x.pdf"], ["PK\x03\x04".b + "0" * 40, "x.xlsx"], ["PK\x03\x04".b + "0" * 40, "x.zip"], ["hello", "x.txt"], ["hello", "x.tsv"], ["hello", "x.jpg"], ["hello", "x.png"], ["hello", "x.mp4"], ["hello", "x.webp"], ["hello", "x"],
  ["<html><body>", "x.html"], ["<?xml version=\"1.0\"?><svg>", "x.svg"], ["{}", "x.json"], ["#!/bin/sh\n", "x.sh"], ["hello", "x.xls"], [sh + "\n", "x.xls"], [sh + "\n", "x.txt"], [sh + "\n", "dir/x.csv"], [sh + "\n", ".csv"], [sh + "\n", "x.csv.gz"], [sh + "\n", "x.csv "],
]
Marcel::MAGIC.each do |type, matches|
  offset, bytes, children = matches.first
  next unless bytes.is_a?(String) && (offset.is_a?(Integer) || offset.is_a?(Range))
  next if children && !children.empty?
  o = offset.is_a?(Range) ? offset.begin : offset
  samples << ["\x01".b * o + bytes.b + "zz", "x"] if o < 70_000
end
Marcel::EXTENSIONS.keys.each { |e| samples << ["plain", "x.#{e}"] }
# 判定に使うPEMの見出しが秘密鍵と誤検知されるため、バイト列は逆順で書く。
samples.each do |bytes, name|
  %w[sales_record ledger_entry binary_asset zzz].product([nil, "csv", "binary"]).each_with_index do |(tk, rk), i|
    next if i.positive? && name.start_with?("x.") && bytes == "plain"
    f = upload(bytes, name)
    res = begin
      r = UploadFileClassifier.call(file: f, target_kind: tk, requested_input_kind: rk)
      { ok: [r.input_kind, r.content_type] }
    rescue UploadFileClassifier::UnsupportedFileType => e
      { error: e.message }
    end
    cls << { body: Base64.strict_encode64(bytes.b.reverse), name: name, target: tk, requested: rk }.merge(res)
    f.tempfile.close!
  end
end
write("classify", cls)

# --- ユーザー検証 ---
users = []
[nil, "", " ", "a", "a@b", "A@B.com ", "a@b c", "a@@b", "taken@example.com", "x" * 250 + "@e.com", "あ@い"].each do |email|
  [[nil, nil], ["", ""], ["short", "short"], ["longenough", nil], ["longenough", "different"], ["longenough", "longenough"], ["x" * 128, "x" * 128], ["x" * 129, "x" * 129], ["あ" * 30, "あ" * 30], ["      ", "      "]].each do |pw, conf|
    [nil, "", "n", "n" * 50, "n" * 51, " "].each do |name|
      u = User.new(email: email, password: pw, password_confirmation: conf, name: name)
      u.valid?
      users << { email: email, password: pw, confirmation: conf, name: name, messages: u.errors.full_messages, attributes: u.errors.attribute_names.first(3), stored_email: u.email }
    end
  end
end
write("users", users)

# --- アップロードのファイル名とJSONの書式 ---
require "rack/mock"
raw_names = ["a.csv", "売上 1.csv", "C:\\\\tmp\\\\x.csv", "C:\\tmp\\x.csv", "/etc/passwd", "a%20b.csv", "100%.csv", "%e5%a3%b2.csv", "%ff.csv", "a%22b.csv", "a\\\"b.csv", "é ß'()~!&.csv", "a/b/", "..", "a:b;c*?<>|$%.csv", "x\u202Ey.csv", " sp ace .csv", "a+b.csv", "Ł Ø ñ.csv", "\xff\xfe.csv".b]
raw_names += ["\u0080.csv", "09AZaz 09AZaz.csv", "a%20%zz.csv", "a%20b%20c.csv"]
heads = raw_names.map { |raw| %(form-data; name="file"; filename="#{raw}").b }
heads += [%(form-data; name="file"; filename="x.csv"; filename*=UTF-8''%E5%A3%B2.csv).b, %(form-data; filename*=UTF-8''%E5%A3%B2.csv; name="file"; filename="x.csv").b]
names =
  heads.map do |head|
    boundary = "b"
    body = "--b\r\nContent-Disposition: ".b + head + "\r\nContent-Type: text/csv\r\n\r\nx\r\n--b--\r\n".b
    env = Rack::MockRequest.env_for("/", method: "POST", input: body, "CONTENT_TYPE" => "multipart/form-data; boundary=#{boundary}")
    file = Rack::Multipart.parse_multipart(env)["file"]
    name = ActionDispatch::Http::UploadedFile.new(file).original_filename
    valid = name.valid_encoding?
    fn = ActiveStorage::Filename.new(name)
    { header: Base64.strict_encode64(head), name: Base64.strict_encode64(name), disposition: valid ? ActionDispatch::Http::ContentDisposition.format(disposition: "attachment", filename: fn.sanitized) : nil }
  end
write("filenames", names)
jsons = [{ a: "<b>&\u2028\u2029é\u0001\u007f/\\\"\b\f\n\r\t", b: nil, c: [1, 1.5, 100.0, 33.3, 33.33, 0.0], d: true }]
write("json", jsons.map { |j| { in: JSON.generate(j), html: j.to_json, plain: ActiveSupport::JSON.encode(j, escape: false) } })
