package main

func runStatic(c *client) {
	html := H{"Accept": "text/html,application/xhtml+xml,*/*;q=0.8"}
	res, _ := c.do("root", "GET", "/", html, "")
	c.do("index.html", "GET", "/index.html", nil, "")
	c.do("spa deep link", "GET", "/imports/12", html, "")
	c.do("spa deep link head", "HEAD", "/imports/12", html, "")
	c.do("spa json accept", "GET", "/imports/12", H{"Accept": "application/json"}, "")
	c.do("spa with extension", "GET", "/foo.png", nil, "")
	c.do("spa encoded", "GET", "/%E3%81%82", html, "")
	c.do("spa bad encoding", "GET", "/%ff", html, "")
	c.do("spa traversal", "GET", "/../Gemfile", html, "")
	c.do("spa encoded traversal", "GET", "/%2e%2e/Gemfile", html, "")
	fav, _ := c.do("favicon", "GET", "/favicon.svg", nil, "")
	c.do("robots", "GET", "/robots.txt", nil, "")
	c.do("directory", "GET", "/assets", html, "")
	c.do("missing asset", "GET", "/assets/none.js", nil, "")
	c.do("404.html", "GET", "/404.html", nil, "")
	c.do("404 extensionless", "GET", "/404", html, "")
	c.do("favicon head", "HEAD", "/favicon.svg", nil, "")
	c.do("favicon post", "POST", "/favicon.svg", nil, "")
	c.do("favicon gzip", "GET", "/favicon.svg", H{"Accept-Encoding": "gzip"}, "")
	if fav != nil {
		c.do("favicon not modified", "GET", "/favicon.svg", H{"If-Modified-Since": fav.Header.Get("Last-Modified")}, "")
	}
	if res != nil {
		c.do("root etag", "GET", "/", H{"If-None-Match": res.Header.Get("Etag"), "If-Modified-Since": res.Header.Get("Last-Modified")}, "")
	}
	c.do("favicon range", "GET", "/favicon.svg", H{"Range": "bytes=0-9"}, "")
	c.do("favicon bad range", "GET", "/favicon.svg", H{"Range": "bytes=999999-"}, "")
	c.do("post root", "POST", "/", html, "")
	c.do("post unknown json", "POST", "/nope", H{"Content-Type": "application/json", "Accept": "application/json"}, "{}")
	c.do("api unknown", "GET", "/api/v1/nope", H{"Accept": "application/json"}, "")
	c.do("api unknown html", "GET", "/api/v1/nope", html, "")
	c.do("api unknown any", "GET", "/api/v1/nope", nil, "")
	c.do("rails unknown", "GET", "/rails/info", html, "")
	c.do("double slash", "GET", "//api/v1/me", html, "")
	up, _ := c.do("up", "GET", "/up", nil, "")
	c.do("up head", "HEAD", "/up", nil, "")
	c.do("up json", "GET", "/up", H{"Accept": "application/json"}, "")
	c.do("up post", "POST", "/up", nil, "")
	if up != nil {
		c.do("up not modified", "GET", "/up", H{"If-None-Match": up.Header.Get("Etag")}, "")
	}
	c.do("unknown method", "TRACE", "/", nil, "")
	c.do("bogus method", "FOO", "/", nil, "")
	c.do("options plain", "OPTIONS", "/api/v1/me", nil, "")
	c.do("request id kept", "GET", "/up", H{"X-Request-Id": "abc def!-1"}, "")
	for _, o := range []string{"http://localhost:5173", "http://evil.example"} {
		c.do("cors simple "+o, "GET", "/api/v1/me", H{"Origin": o, "Accept": "application/json"}, "")
		c.do("cors static "+o, "GET", "/favicon.svg", H{"Origin": o}, "")
		c.do("cors preflight "+o, "OPTIONS", "/api/v1/me", H{"Origin": o, "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization,x-foo"}, "")
		c.do("cors preflight bad method "+o, "OPTIONS", "/api/v1/me", H{"Origin": o, "Access-Control-Request-Method": "TRACE"}, "")
	}
	c.do("cable without upgrade", "GET", "/cable", nil, "")
	c.do("cable post", "POST", "/cable", nil, "")
	c.do("host header", "GET", "/up", H{"Host": "evil.example"}, "")
}
