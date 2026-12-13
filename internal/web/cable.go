package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/coder/websocket"

	"github.com/okamyuji/bulk_file_importer_go/internal/cable"
	"github.com/okamyuji/bulk_file_importer_go/internal/jwt"
	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	cableProtocol = "actioncable-v1-json"
	pingInterval  = 3 * time.Second
	writeTimeout  = 10 * time.Second
	// outgoingLimit 読み取りが遅い相手のために溜める通知の数。超えたら切断し、画面側の再接続に任せる。
	outgoingLimit = 256
)

var bearerPrefix = regexp.MustCompile(`^Bearer\s+`)

type disconnect struct {
	Type      string `json:"type"`
	Reason    string `json:"reason"`
	Reconnect bool   `json:"reconnect"`
}

type cableConn struct {
	server *Server
	ws     *websocket.Conn
	user   *store.User
	out    chan []byte
	stop   context.CancelFunc
	// subscriptions 購読の識別子と解除の手続き。
	subscriptions map[string]func()
}

// sameOrigin 本番では、画面を配信しているホストからの接続だけを許す。
func (s *Server) sameOrigin(r *http.Request) bool {
	return !s.config.Production || r.Header.Get("Origin") == "https://"+r.Host
}

// cable WebSocketの接続を受け持つ。経路が違えばfalseを返す。
func (s *Server) cable(q *request) bool {
	if q.path != "/cable" {
		return false
	}
	if !headerHas(q.Header, "Connection", "upgrade") || !headerHas(q.Header, "Upgrade", "websocket") || q.Method != http.MethodGet || !s.sameOrigin(q.Request) {
		q.send(&response{status: http.StatusNotFound, contentType: "text/plain; charset=utf-8", body: []byte("Page not found"), cached: true})
		return true
	}
	ws, err := websocket.Accept(q.w, q.Request, &websocket.AcceptOptions{Subprotocols: []string{cableProtocol}, InsecureSkipVerify: true})
	if err != nil {
		return true
	}
	defer ws.CloseNow()

	user, err := s.cableUser(q)
	if err != nil {
		s.log.Error(q.Context(), "[ActionCable] %v", err)
		ws.Close(websocket.StatusInternalError, "")
		return true
	}
	ctx, stop := context.WithCancel(q.Context())
	defer stop()
	c := &cableConn{server: s, ws: ws, user: user, out: make(chan []byte, outgoingLimit), stop: stop, subscriptions: map[string]func(){}}
	if user == nil {
		c.write(ctx, railsfmt.JSON(disconnect{"disconnect", "unauthorized", false}))
		ws.Close(websocket.StatusNormalClosure, "")
		return true
	}
	go c.read(ctx)
	c.serve(ctx)
	return true
}

func (s *Server) cableUser(q *request) (*store.User, error) {
	token := q.URL.Query().Get("token")
	if token == "" {
		token = bearerPrefix.ReplaceAllString(q.Header.Get("Authorization"), "")
	}
	claims, err := jwt.Decode(s.config.JWTSecret, token, time.Now())
	if err != nil {
		return nil, nil
	}
	user, err := s.db.UserByID(q.Context(), subject(claims))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if revoked, err := s.db.TokenRevoked(q.Context(), claims.JTI()); err != nil || revoked {
		return nil, err
	}
	return &user, nil
}

func (c *cableConn) write(ctx context.Context, message []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.ws.Write(ctx, websocket.MessageText, message)
}

// push 送信待ちに積む。あふれたら接続を切る。
func (c *cableConn) push(message []byte) {
	select {
	case c.out <- message:
	default:
		c.stop()
	}
}

// serve 通知と生存確認を送り続ける。
func (c *cableConn) serve(ctx context.Context) {
	if c.write(ctx, []byte(`{"type":"welcome"}`)) != nil {
		return
	}
	tick := time.NewTicker(pingInterval)
	defer tick.Stop()
	for {
		var message []byte
		select {
		case <-ctx.Done():
			return
		case <-c.server.closing:
			c.write(ctx, railsfmt.JSON(disconnect{"disconnect", "server_restart", true}))
			c.ws.Close(websocket.StatusNormalClosure, "")
			return
		case now := <-tick.C:
			message = railsfmt.JSON(struct {
				Type    string `json:"type"`
				Message int64  `json:"message"`
			}{"ping", now.Unix()})
		case message = <-c.out:
		}
		if c.write(ctx, message) != nil {
			return
		}
	}
}

func (c *cableConn) read(ctx context.Context) {
	defer c.stop()
	defer func() {
		for _, cancel := range c.subscriptions {
			cancel()
		}
	}()
	for {
		_, body, err := c.ws.Read(ctx)
		if err != nil {
			return
		}
		var command struct{ Command, Identifier string }
		if json.Unmarshal(body, &command) != nil {
			continue
		}
		switch command.Command {
		case "subscribe":
			if err := c.subscribe(ctx, command.Identifier); err != nil && ctx.Err() == nil {
				c.server.log.Error(ctx, "[ActionCable] subscribing failed: %v", err)
			}
		case "unsubscribe":
			if cancel, ok := c.subscriptions[command.Identifier]; ok {
				cancel()
				delete(c.subscriptions, command.Identifier)
			}
		}
	}
}

func (c *cableConn) subscribe(ctx context.Context, identifier string) error {
	var options map[string]any
	if _, exists := c.subscriptions[identifier]; exists || json.Unmarshal([]byte(identifier), &options) != nil || options["channel"] != "FileImportChannel" {
		return nil
	}
	reply := func(kind string) {
		c.push(railsfmt.HTMLSafeJSON(struct {
			Identifier string `json:"identifier"`
			Type       string `json:"type"`
		}{identifier, kind}))
	}
	var id int64
	switch v := options["file_import_id"].(type) {
	case float64:
		id = int64(v)
	case string:
		id = recordID(v)
	}
	f, err := c.server.db.Import(ctx, id)
	if errors.Is(err, store.ErrNotFound) || err == nil && f.UserID != c.user.ID {
		reply("reject_subscription")
		return nil
	}
	if err != nil {
		return err
	}
	cancel, err := c.server.hub.Subscribe(ctx, cable.ImportStream(f.ID), func() { reply("confirm_subscription") }, func(payload []byte) {
		c.push(railsfmt.HTMLSafeJSON(struct {
			Identifier string          `json:"identifier"`
			Message    json.RawMessage `json:"message"`
		}{identifier, payload}))
	})
	if err != nil {
		return err
	}
	c.subscriptions[identifier] = cancel
	return nil
}
