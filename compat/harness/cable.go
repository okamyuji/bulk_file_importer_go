package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
)

func runCable(c *client, base string) {
	alice, bob := c.vars["alice"], c.vars["bob"]
	session := func(name, query string, h http.Header, protocols []string, steps func(send func(string), recv func() string)) {
		fmt.Fprintf(c.out, "### cable %s\n", name)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		conn, res, err := websocket.Dial(ctx, strings.Replace(base, "http", "ws", 1)+"/cable"+query, &websocket.DialOptions{HTTPHeader: h, Subprotocols: protocols})
		if err != nil {
			status := 0
			if res != nil {
				status = res.StatusCode
			}
			fmt.Fprintf(c.out, "handshake failed: %d\n\n", status)
			return
		}
		defer conn.CloseNow()
		fmt.Fprintf(c.out, "subprotocol=%q\n", conn.Subprotocol())
		type frame struct {
			data []byte
			err  error
		}
		frames := make(chan frame, 64)
		go func() {
			for {
				_, b, err := conn.Read(ctx)
				frames <- frame{b, err}
				if err != nil {
					return
				}
			}
		}()
		recv := func() string {
			deadline := time.After(2 * time.Second)
			for {
				select {
				case <-deadline:
					fmt.Fprintln(c.out, "< (silence)")
					return ""
				case f := <-frames:
					if f.err != nil {
						fmt.Fprintf(c.out, "< close %d\n", websocket.CloseStatus(f.err))
						frames <- f
						return ""
					}
					var m struct{ Type string }
					json.Unmarshal(f.data, &m)
					if m.Type == "ping" {
						continue
					}
					fmt.Fprintf(c.out, "< %s\n", normalize(string(f.data)))
					return string(f.data)
				}
			}
		}
		send := func(s string) {
			fmt.Fprintf(c.out, "> %s\n", s)
			conn.Write(ctx, websocket.MessageText, []byte(s))
		}
		steps(send, recv)
		fmt.Fprintln(c.out)
	}
	v1 := []string{"actioncable-v1-json", "actioncable-unsupported"}
	// 本番モードは前段がTLSを終端する前提で、同一オリジンをhttpsとして判定する。
	sameOrigin := strings.Replace(base, "http:", "https:", 1)
	origin := http.Header{"Origin": {sameOrigin}}
	sub := func(id string) string {
		ident, _ := json.Marshal(`{"channel":"FileImportChannel","file_import_id":` + id + `}`)
		return string(ident)
	}
	cmd := func(command, ident string) string { return `{"command":"` + command + `","identifier":` + ident + `}` }
	drain := func(_ func(string), recv func() string) { recv(); recv() }

	session("no token", "", origin, v1, drain)
	session("bad token", "?token=garbage", origin, v1, drain)
	session("revoked token", "?token="+c.vars["revoked"], origin, v1, drain)
	session("no origin", "?token="+alice, nil, v1, drain)
	session("plain http origin", "?token="+alice, http.Header{"Origin": {base}}, v1, drain)
	session("foreign origin", "?token="+alice, http.Header{"Origin": {"http://evil.example"}}, v1, drain)
	session("frontend origin", "?token="+alice, http.Header{"Origin": {"http://localhost:5173"}}, v1, drain)
	session("no subprotocol", "?token="+alice, origin, nil, func(_ func(string), recv func() string) { recv() })
	session("header token", "", http.Header{"Origin": {sameOrigin}, "Authorization": {"Bearer " + alice}}, v1, func(_ func(string), recv func() string) { recv() })
	session("subscribe own and others", "?token="+bob, origin, v1, func(send func(string), recv func() string) {
		recv()
		send(cmd("subscribe", sub("1")))
		recv()
		send(cmd("subscribe", sub("99999")))
		recv()
	})
	session("bad commands", "?token="+alice, origin, v1, func(send func(string), recv func() string) {
		recv()
		ident, _ := json.Marshal(`{"channel":"Nope"}`)
		send(cmd("subscribe", string(ident)))
		send(cmd("unknown", sub("1")))
		send(cmd("unsubscribe", sub("1")))
		send("not json")
		recv()
		send(cmd("subscribe", sub("1")))
		recv()
		send(cmd("subscribe", sub("1")))
		send(cmd("message", sub("1")))
		send(cmd("unsubscribe", sub("1")))
		recv()
	})
	for _, f := range []struct {
		name  string
		parts []part
	}{
		{"csv", []part{{"file", "live.csv", "text/csv", salesHeader + "2026-01-01,L,P,1,1,1,x\nbad,L,P,1,1,1,x\n"}, {name: "target_kind", body: "sales_record"}}},
		{"binary", []part{{"file", "live.png", "image/png", pngBytes}, {name: "target_kind", body: "binary_asset"}}},
	} {
		// 分割前に購読を終えるには採番を先読みする必要があるため、次に作られるidを購読できるまで再送する。
		session("live "+f.name, "?token="+alice, origin, v1, func(send func(string), recv func() string) {
			recv()
			id := c.upload("live "+f.name, alice, f.parts...)
			ident := sub(id)
			conn := cmd("subscribe", ident)
			send(conn)
			for i := 0; i < 8; i++ {
				if m := recv(); m == "" || strings.Contains(m, "import_finalized") {
					break
				}
			}
		})
	}
}
