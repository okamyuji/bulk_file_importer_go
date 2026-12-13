# frozen_string_literal: true

# Railsのallow_browser(versions: :modern)と同じ規則で、User-Agentごとの可否を書き出す。
#   cd <移植元> && bundle exec ruby <このファイル> > compat/golden/browsers.jsonl
require "json"; require "useragent"
MIN={"safari"=>"17.2","chrome"=>"120","firefox"=>"121","opera"=>"106"}
W="Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) "
M="Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) "
I="Mozilla/5.0 (iPhone; CPU iPhone OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) "
A="Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) "
list=["compat","curl/8.0","",W+"Chrome/119.0.0.0 Safari/537.36",W+"Chrome/120.0.0.0 Safari/537.36",W+"Chrome/131.0.0.0 Safari/537.36",W+"Chrome/99.0 Safari/537.36",
W+"Chrome/100.0.0.0 Safari/537.36 Edg/100.0.0.0",W+"Chrome/100.0 Safari/537.36 Edge/18.0",W+"Chrome/119.0.0.0 Safari/537.36 OPR/105.0.0.0",W+"Chrome/120.0.0.0 Safari/537.36 OPR/106.0.0.0",W+"Chrome/100.0.0.0 Safari/537.36 Vivaldi/5.1",
M+"Version/17.1 Safari/605.1.15",M+"Version/17.2 Safari/605.1.15",M+"Version/17.2.1 Safari/605.1.15",M+"Version/17.10 Safari/605.1.15",M+"Version/18.0 Safari/605.1.15",M+"Version/9.1.2 Safari/605.1.15",M+"Safari/605.1.15",M,
I+"Version/17.1 Mobile/15E148 Safari/604.1",I+"Version/18.1 Mobile/15E148 Safari/604.1",I+"CriOS/119.0 Mobile/15E148 Safari/604.1",I+"CriOS/130.0 Mobile/15E148 Safari/604.1",I+"FxiOS/120.0 Mobile/15E148 Safari/605.1.15",I+"Mobile/15E148",
A+"Chrome/119.0.0.0 Mobile Safari/537.36",A+"Chrome/130.0.0.0 Mobile Safari/537.36","Mozilla/5.0 (Linux; U; Android 4.0.3; ja-jp) AppleWebKit/534.30 (KHTML, like Gecko) Version/4.0 Mobile Safari/534.30",
"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0","Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:121.0) Gecko/20100101 Firefox/121.0","Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0",
"Mozilla/5.0 (Windows NT 10.0; WOW64; Trident/7.0; rv:11.0) like Gecko","Mozilla/4.0 (compatible; MSIE 8.0; Windows NT 6.1)","Opera/9.80 (Windows NT 6.1; WOW64) Presto/2.12.388 Version/12.18",
"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)","Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Googlebot/2.1; +http://www.google.com/bot.html) Chrome/100.0.0.0 Safari/537.36",
W+"HeadlessChrome/119.0.0.0 Safari/537.36",W+"SamsungBrowser/23.0 Chrome/115.0.0.0 Safari/537.36","Chrome/119","Firefox/50","Safari/600","Version/10","Mozilla/5.0","PostmanRuntime/7.1"]
list.each{|s| u=UserAgent.parse(s); n=(u.browser||"").downcase; n="ie" if n=="internet explorer"
v=u.version.to_s
b= s.strip!="" && v!="" && (n=="ie" || MIN.key?(n)) && !u.bot? && (n=="ie" || u.version < UserAgent::Version.new(MIN[n]))
puts JSON.generate({user_agent: s, blocked: !!b})
warn "#{!!b} #{n} #{v} | #{s[-70..]||s}"}
