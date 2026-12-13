package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func sign(secret, header string, claims map[string]any) string {
	body, _ := json.Marshal(claims)
	unsigned := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString(body)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(unsigned))
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func token(text string) string {
	var v struct{ Token string }
	json.Unmarshal([]byte(text), &v)
	return v.Token
}

func runAuth(c *client, secret string) {
	const reg, ses, pw = "/api/v1/registrations", "/api/v1/sessions", "/api/v1/password"
	signup := func(name, body string) string {
		_, t := c.json("signup "+name, "POST", reg, "", body)
		return token(t)
	}
	c.vars["alice"] = signup("ok", `{"user":{"email":"alice@example.com","password":"password1","password_confirmation":"password1","name":"Alice"}}`)
	c.vars["bob"] = signup("normalizes email", `{"user":{"email":"  BOB@Example.com ","password":"password1","name":"ボブ"}}`)
	signup("duplicate", `{"user":{"email":"ALICE@example.com","password":"password1","name":"A"}}`)
	signup("all blank", `{"user":{"email":"","password":"","name":""}}`)
	signup("only email", `{"user":{"email":"x"}}`)
	signup("short and mismatch", `{"user":{"email":"c@example.com","password":"abc","password_confirmation":"abd","name":"C"}}`)
	signup("blank confirmation", `{"user":{"email":"c2@example.com","password":"abcdefg","password_confirmation":"","name":"C"}}`)
	signup("long name", `{"user":{"email":"c@example.com","password":"password1","name":"`+strings.Repeat("あ", 51)+`"}}`)
	signup("name 50", `{"user":{"email":"n50@example.com","password":"password1","name":"`+strings.Repeat("あ", 50)+`"}}`)
	signup("password 129", `{"user":{"email":"c@example.com","password":"`+strings.Repeat("a", 129)+`","name":"C"}}`)
	signup("password 73", `{"user":{"email":"p73@example.com","password":"`+strings.Repeat("a", 73)+`","name":"C"}}`)
	signup("email with two ats", `{"user":{"email":"a@b@c","password":"password1","name":"C"}}`)
	signup("html in email", `{"user":{"email":"<b>&'","password":"password1","name":"C"}}`)
	signup("html in name", `{"user":{"email":"html@example.com","password":"password1","name":"<b>& é"}}`)
	signup("unpermitted key", `{"user":{"email":"un@example.com","password":"password1","name":"C","id":99,"admin":true}}`)
	signup("numeric values", `{"user":{"email":"num@example.com","password":12345678,"name":42}}`)
	signup("array value", `{"user":{"email":["a"],"password":"password1","name":"C"}}`)
	signup("null values", `{"user":{"email":null,"password":null,"name":null}}`)
	signup("long email", `{"user":{"email":"`+strings.Repeat("a", 250)+`@example.com","password":"password1","name":"C"}}`)
	signup("missing user", `{}`)
	signup("user is string", `{"user":"x"}`)
	signup("user is empty", `{"user":{}}`)
	signup("user is array", `{"user":[{"email":"a@a"}]}`)
	signup("flat params", `{"email":"flat@example.com","password":"password1","name":"Flat"}`)
	signup("malformed json", `{"user":`)
	signup("json array", `[1]`)
	formHeaders := H{"Content-Type": "application/x-www-form-urlencoded"}
	c.do("signup form", "POST", reg, formHeaders, "user[email]=form%40example.com&user[password]=password1&user[name]=Form")
	c.do("signup query", "POST", reg+"?user[email]=query%40example.com&user[password]=password1&user[name]=Q", nil, "")
	mct, mbody := form(part{name: "user[email]", body: "multi@example.com"}, part{name: "user[password]", body: "password1"}, part{name: "user[name]", body: "M"})
	c.do("signup multipart", "POST", reg, H{"Content-Type": mct}, mbody)
	c.do("signup text/plain", "POST", reg, H{"Content-Type": "text/plain"}, `{"user":{"email":"plain@example.com","password":"password1","name":"P"}}`)
	signup("bool values", `{"user":{"email":"bool@example.com","password":"password1","name":true}}`)
	signup("float name", `{"user":{"email":"float@example.com","password":"password1","name":1.50}}`)
	signup("invalid utf8", "{\"user\":{\"email\":\"u@example.com\",\"password\":\"password1\",\"name\":\"\xff\"}}")
	signup("nul in name", `{"user":{"email":"nul@example.com","password":"password1","name":"a\u0000b"}}`)
	signup("nul in password", `{"user":{"email":"nulpw@example.com","password":"pass\u0000word1","name":"N"}}`)
	signup("short password with nul", `{"user":{"email":"nulpw@example.com","password":"a\u0000","password_confirmation":"b","name":"N"}}`)
	signup("blank japanese space", `{"user":{"email":"sp@example.com","password":"password1","name":"　"}}`)
	c.do("signup no body", "POST", reg, nil, "")

	login := func(name, body string) string {
		_, t := c.json("login "+name, "POST", ses, "", body)
		return token(t)
	}
	login("ok", `{"user":{"email":" Alice@EXAMPLE.com","password":"password1"}}`)
	login("wrong password", `{"user":{"email":"alice@example.com","password":"nope"}}`)
	login("unknown", `{"user":{"email":"nobody@example.com","password":"password1"}}`)
	login("blank password", `{"user":{"email":"alice@example.com","password":""}}`)
	login("missing password", `{"user":{"email":"alice@example.com"}}`)
	login("missing user", `{}`)
	login("user string", `{"user":"x"}`)
	login("user empty", `{"user":{}}`)
	login("user array", `{"user":["a"]}`)
	login("email array", `{"user":{"email":["alice@example.com"],"password":"password1"}}`)
	login("email number", `{"user":{"email":1,"password":"password1"}}`)
	login("password number", `{"user":{"email":"num@example.com","password":12345678}}`)
	login("password array", `{"user":{"email":"alice@example.com","password":["password1"]}}`)
	login("password spaces", `{"user":{"email":"alice@example.com","password":"   "}}`)
	login("password false", `{"user":{"email":"alice@example.com","password":false}}`)
	login("password hash", `{"user":{"email":"alice@example.com","password":{"a":"b"}}}`)
	login("password with nul", `{"user":{"email":"alice@example.com","password":"password1\u0000"}}`)
	login("password repeated after nul", `{"user":{"email":"alice@example.com","password":"password1\u0000password1"}}`)
	login("unknown email, password with nul", `{"user":{"email":"nobody@example.com","password":"a\u0000"}}`)
	login("email with nul", `{"user":{"email":"alice@example.com\u0000","password":"password1"}}`)
	login("password 73 truncated", `{"user":{"email":"p73@example.com","password":"`+strings.Repeat("a", 72)+`"}}`)
	login("flat", `{"email":"alice@example.com","password":"password1"}`)
	login("malformed", `{`)
	c.do("login form accept any", "POST", ses, H{"Content-Type": "application/x-www-form-urlencoded", "Accept": "*/*"}, "user[email]=alice%40example.com&user[password]=password1")
	c.do("login no accept", "POST", ses, H{"Content-Type": "application/json"}, `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.do("login accept html", "POST", ses, H{"Content-Type": "application/json", "Accept": "text/html"}, `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.do("login accept html ok", "POST", ses, H{"Content-Type": "application/json", "Accept": "text/html"}, `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.json("login while signed in", "POST", ses, c.vars["bob"], `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.json("login wrong while signed in", "POST", ses, c.vars["bob"], `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.json("login with garbage token", "POST", ses, "garbage", `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.json("login wrong with garbage token", "POST", ses, "garbage", `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.json("login json path", "POST", ses+".json", "", `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.json("login wrong json path", "POST", ses+".json", "", `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.json("login json path with garbage token", "POST", ses+".json", "garbage", `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.json("login wrong format param", "POST", ses+"?format=xml", "", `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.do("me with empty aud", "GET", "/api/v1/me", H{"Accept": "application/json", "Authorization": "Bearer " + c.vars["bob"], "JWT-AUD": ""}, "")
	_, emptyAud := c.do("login with empty aud", "POST", ses, H{"Content-Type": "application/json", "Accept": "application/json", "JWT-AUD": ""}, `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.do("me with empty aud token", "GET", "/api/v1/me", H{"Accept": "application/json", "Authorization": "Bearer " + token(emptyAud), "JWT-AUD": ""}, "")
	c.json("me with empty aud token without header", "GET", "/api/v1/me", token(emptyAud), "")
	c.json("login wrong json path while signed in", "POST", ses+".json", c.vars["bob"], `{"user":{"email":"alice@example.com","password":"bad"}}`)
	c.json("sessions new", "GET", ses, "", "")
	c.json("sessions new signed in", "GET", ses, c.vars["bob"], "")
	c.json("sessions put", "PUT", ses, "", `{}`)

	me := "/api/v1/me"
	now := time.Now().Unix()
	claims := func(sub any, exp int64) map[string]any {
		return map[string]any{"jti": "j1", "sub": sub, "scp": "user", "aud": nil, "iat": now, "exp": exp}
	}
	const hs = `{"alg":"HS256"}`
	c.json("me", "GET", me, c.vars["alice"], "")
	c.json("me unicode", "GET", me, c.vars["bob"], "")
	c.json("me head", "HEAD", me, c.vars["alice"], "")
	c.json("me none", "GET", me, "", "")
	c.json("me garbage", "GET", me, "garbage", "")
	c.json("me expired", "GET", me, sign(secret, hs, claims("1", now-10)), "")
	c.json("me wrong key", "GET", me, sign(secret+"x", hs, claims("1", now+100)), "")
	c.json("me alg none", "GET", me, sign(secret, `{"alg":"none"}`, claims("1", now+100)), "")
	c.json("me hs512 header", "GET", me, sign(secret, `{"alg":"HS512"}`, claims("1", now+100)), "")
	c.json("me unknown user", "GET", me, sign(secret, hs, claims("9999", now+100)), "")
	c.json("me numeric sub", "GET", me, sign(secret, hs, claims(1, now+100)), "")
	c.json("me no exp", "GET", me, sign(secret, hs, map[string]any{"jti": "j2", "sub": "1", "scp": "user"}), "")
	c.json("me no jti", "GET", me, sign(secret, hs, map[string]any{"sub": "1", "scp": "user", "exp": now + 100}), "")
	c.json("me no scope", "GET", me, sign(secret, hs, map[string]any{"sub": "1", "jti": "j3", "exp": now + 100}), "")
	c.json("me other scope", "GET", me, sign(secret, hs, map[string]any{"sub": "1", "jti": "j3", "scp": "admin", "exp": now + 100}), "")
	c.json("me with aud", "GET", me, sign(secret, hs, map[string]any{"sub": "1", "jti": "j3", "scp": "user", "aud": "x", "exp": now + 100}), "")
	for _, a := range []string{"*/*", "text/html", "application/json, text/plain, */*", "text/plain", "application/xml", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "bogus"} {
		c.do("me accept "+a, "GET", me, H{"Accept": a}, "")
		c.do("me authed accept "+a, "GET", me, H{"Accept": a, "Authorization": "Bearer " + c.vars["alice"]}, "")
	}
	c.do("me lowercase bearer", "GET", me, H{"Authorization": "bearer " + c.vars["alice"]}, "")
	c.do("me basic", "GET", me, H{"Authorization": "Basic YTpi"}, "")
	c.do("me json suffix", "GET", me+".json", nil, "")
	c.do("me xml suffix", "GET", me+".xml", nil, "")
	c.do("me xml suffix authed", "GET", me+".xml", H{"Authorization": "Bearer " + c.vars["alice"]}, "")
	c.do("me jwt-aud", "GET", me, H{"Authorization": "Bearer " + c.vars["alice"], "Jwt-Aud": "web"}, "")
	c.do("me bearer only", "GET", me, H{"Authorization": "Bearer"}, "")
	c.do("me format param", "GET", me+"?format=xml", nil, "")
	c.do("me xhr", "GET", me, H{"X-Requested-With": "XMLHttpRequest"}, "")
	c.json("me trailing slash", "GET", me+"/", c.vars["alice"], "")
	c.json("me post", "POST", me, c.vars["alice"], `{}`)

	c.json("logout none", "DELETE", ses, "", "")
	c.json("logout garbage", "DELETE", ses, "garbage", "")
	tmp := login("for logout", `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.json("logout", "DELETE", ses, tmp, "")
	c.json("me revoked", "GET", me, tmp, "")
	c.json("logout revoked", "DELETE", ses, tmp, "")
	c.vars["revoked"] = tmp
	c.json("logout expired", "DELETE", ses, sign(secret, hs, claims("1", now-10)), "")
	for _, suffix := range []string{".json", "/"} {
		tmp = login("for logout "+suffix, `{"user":{"email":"alice@example.com","password":"password1"}}`)
		c.json("logout with suffix "+suffix, "DELETE", ses+suffix, tmp, "")
		c.json("me after logout "+suffix, "GET", me, tmp, "")
	}
	c.do("logout basic", "DELETE", ses, H{"Authorization": "Basic YTpi"}, "")
	logout := func(name string, claims map[string]any) {
		c.json("logout "+name, "DELETE", ses, sign(secret, hs, claims), "")
	}
	logout("unknown user", map[string]any{"jti": "l1", "sub": "9999", "scp": "user", "exp": now + 100})
	logout("numeric sub", map[string]any{"jti": "l2", "sub": 1, "scp": "user", "exp": now + 100})
	logout("no sub", map[string]any{"jti": "l3", "scp": "user", "exp": now + 100})
	tmp = login("for override", `{"user":{"email":"alice@example.com","password":"password1"}}`)
	c.do("logout by method override", "POST", ses, H{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Authorization": "Bearer " + tmp}, "_method=delete")
	c.do("logout by override header", "POST", ses, H{"X-Http-Method-Override": "DELETE", "Accept": "application/json", "Authorization": "Bearer " + tmp}, "")

	const form = "application/x-www-form-urlencoded"
	nested := func(depth int) string { return "a" + strings.Repeat("[b]", depth) + "=1" }
	for _, n := range []int{99, 100} {
		c.json(fmt.Sprintf("query depth %d", n), "POST", ses+"?"+nested(n), "", "")
		c.json(fmt.Sprintf("json depth %d", n+1), "POST", ses, "", strings.Repeat(`{"a":`, n+1)+"1"+strings.Repeat("}", n+1))
	}
	for _, f := range [][2]string{{"depth 31", nested(31)}, {"depth 32", nested(32)}, {"4096 pairs", strings.Repeat("a=1&", 4095) + "a=1"}, {"4097 pairs", strings.Repeat("a=1&", 4096) + "a=1"}} {
		c.do("form "+f[0], "POST", ses, H{"Content-Type": form, "Accept": "application/json"}, f[1])
	}
	for _, n := range []int{10240, 10241} {
		c.json(fmt.Sprintf("query bytes %d", n), "GET", me+"?"+strings.Repeat("a", n), "", "")
		c.do(fmt.Sprintf("header name bytes %d", n-9984), "GET", me, H{strings.Repeat("a", n-9984): "x"}, "")
		c.do(fmt.Sprintf("header value bytes %d", n*8), "GET", me, H{"X-A": strings.Repeat("a", n*8)}, "")
	}
	many := H{}
	for i := range 600 {
		many[fmt.Sprintf("X-%d", i)] = "a"
	}
	c.do("600 headers", "GET", me, many, "")
	for _, n := range []int{50000, 60000} {
		c.do(fmt.Sprintf("two header values of %d", n), "GET", me, H{"X-A": strings.Repeat("a", n), "X-B": strings.Repeat("b", n)}, "")
	}
	for _, path := range []string{me, "/api/v1/file_imports/1", "/api/v1/file_imports/1/retry", "/api/v1/nope", "/nope"} {
		c.json("broken query", "GET", path+"?a=%zz", c.vars["alice"], "")
		c.json("broken query post", "POST", path+"?a=%zz", c.vars["alice"], "")
	}

	c.json("password new", "GET", pw+"/new", "", "")
	c.json("password new signed in", "GET", pw+"/new", c.vars["alice"], "")
	c.json("password edit", "GET", pw+"/edit", "", "")
	c.json("password edit token", "GET", pw+"/edit?reset_password_token=abc", "", "")
	c.json("password create unknown", "POST", pw, "", `{"user":{"email":"nobody@example.com"}}`)
	c.json("password create blank", "POST", pw, "", `{"user":{"email":""}}`)
	c.json("password create missing", "POST", pw, "", `{}`)
	c.json("password create known", "POST", pw, "", `{"user":{"email":"alice@example.com"}}`)
	c.json("password update bad token", "PUT", pw, "", `{"user":{"reset_password_token":"bad","password":"password2","password_confirmation":"password2"}}`)
	c.json("password update no token", "PATCH", pw, "", `{"user":{"password":"password2"}}`)
	c.json("password update missing", "PUT", pw, "", `{}`)
	c.json("registration cancel", "GET", reg+"/cancel", "", "")
	c.json("registration sign_up", "GET", reg+"/sign_up", "", "")
	c.json("registration sign_up signed in", "GET", reg+"/sign_up", c.vars["alice"], "")
	c.json("registration edit", "GET", reg+"/edit", "", "")
	c.json("registration edit signed in", "GET", reg+"/edit", c.vars["alice"], "")
	c.json("registration update", "PATCH", reg, "", `{"user":{"name":"Z"}}`)
	c.json("registration update signed in", "PATCH", reg, c.vars["alice"], `{"user":{"name":"Z"}}`)
	c.json("registration destroy", "DELETE", reg, "", "")
	c.json("registration destroy signed in", "DELETE", reg, c.vars["alice"], "")
	c.json("registration index", "GET", reg, "", "")
}
