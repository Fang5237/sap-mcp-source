package sap

import (
	"crypto/rand"
	"strings"
	"time"
)

func retain(n node) node {
	if d, ok := n.(*dispatch); ok {
		d.obj.AddRef()
	}
	return n
}
func (c *controller) adopt(app, conn, s node, id identity, owned bool, l *lease) {
	prev := c.binding
	c.auditSession = rand.Text()[:12]
	c.binding = &binding{retain(app), retain(conn), retain(s), id, owned, l}
	if prev != nil && prev.lock == l {
		prev.lock = nil
	}
	prev.close()
}
func (c *controller) bind(app, conn, s node, owned bool) (Result, error) {
	if e := ready(s, 8*time.Second); e != nil {
		return nil, e
	}
	id, e := c.identify(s)
	if e != nil {
		return nil, e
	}
	if b := c.binding; b != nil && b.id == id {
		return info(b.sess)
	}
	l, e := claim(id.window)
	if e != nil {
		return nil, e
	}
	r, e := info(s)
	if e != nil {
		l.close()
		return nil, e
	}
	c.adopt(app, conn, s, id, owned, l)
	return r, nil
}
func (c *controller) existing(a args) (Result, error) {
	apps, e := c.apps()
	if e != nil {
		return nil, e
	}
	defer releaseAll(apps)
	if a.i("engine_index") >= len(apps) {
		return nil, fail("INDEX_OUT_OF_RANGE", "引擎序号超出范围，请重新列出连接。")
	}
	app := apps[a.i("engine_index")]
	conn, e := at(app, "Connections", a.i("connection_index"))
	if e != nil {
		return nil, e
	}
	defer conn.release()
	s, e := at(conn, "Sessions", a.i("session_index"))
	if e != nil {
		return nil, e
	}
	defer s.release()
	return c.bind(app, conn, s, false)
}
func (c *controller) connect(a args) (Result, error) {
	l, e := c.lookup(a)
	if e != nil {
		return nil, e
	}
	apps, e := c.apps()
	if e != nil {
		return nil, e
	}
	defer releaseAll(apps)
	ai := a.i("engine_index")
	if ai >= len(apps) {
		return nil, invalid("请选择有效的 SAP 引擎。")
	}
	app := apps[ai]
	// OpenConnection and the login keystroke are never retried on another engine.
	conn, e := obj(app, call, "OpenConnection", a.s("system_description"), true)
	if e != nil {
		return nil, e
	}
	defer conn.release()
	s, e := at(conn, "Sessions", 0)
	if e != nil {
		return nil, e
	}
	defer s.release()
	if e = ready(s, 12*time.Second); e != nil {
		return nil, e
	}
	before, e := c.identify(s)
	if e != nil {
		return nil, e
	}
	lock, e := claim(before.window)
	if e != nil {
		return nil, e
	}
	defer func() {
		if lock != nil {
			lock.close()
		}
	}()
	if before.user == "" {
		for _, f := range []field{{"txtRSYST-MANDT", l.client}, {"txtRSYST-BNAME", l.user}, {"txtRSYST-LANGU", l.lang}, {"pwdRSYST-BCODE", l.password}} {
			if f.value == "" {
				continue
			}
			if e = setField(s, "wnd[0]/usr/"+f.id, f.value); e != nil {
				return nil, fail("LOGIN_FIELD", "无法填写登录字段，请检查 SAP 登录窗口。未重复提交。")
			}
		}
		if l.password != "" {
			if e = pressKey(s, "wnd[0]", 0); e != nil {
				return nil, e
			}
			if e = ready(s, 20*time.Second); e != nil {
				return nil, e
			}
		}
	}
	id, e := c.identify(s)
	if e != nil {
		return nil, e
	}
	if id.window != before.window {
		fresh, err := claim(id.window)
		if err != nil {
			return nil, err
		}
		lock.close()
		lock = fresh
	}
	if id.user == "" {
		return nil, fail("LOGIN_REQUIRED", "尚未确认登录成功。请在 SAP 中处理登录或提示窗口，然后使用 sap_connect_existing。")
	}
	if (l.user != "" && !strings.EqualFold(id.user, l.user)) || (l.client != "" && l.client != id.client) {
		return nil, fail("LOGIN_MISMATCH", "实际登录用户或客户端与请求不符，未接管窗口。")
	}
	win, e := obj(s, get, "ActiveWindow")
	if e != nil {
		return nil, e
	}
	active := text(win, "Id")
	win.release()
	if !strings.HasSuffix(active, "wnd[0]") {
		return nil, fail("LOGIN_DIALOG", "存在未处理的 SAP 登录弹窗，请手动确认。")
	}
	r, e := info(s)
	if e != nil {
		return nil, e
	}
	c.adopt(app, conn, s, id, true, lock)
	lock = nil
	return r, nil
}

// Recover only an identical session. Never pick a new target by ordinal or focus.
func (c *controller) recoverBinding() bool {
	old := c.binding
	apps, e := c.apps()
	if e != nil {
		return false
	}
	defer releaseAll(apps)
	for _, app := range apps {
		conns, size, e := children(app, "Connections")
		if e != nil {
			continue
		}
		for ci := 0; ci < size; ci++ {
			conn, e := item(conns, ci)
			if e != nil {
				continue
			}
			sessions, count, e := children(conn, "Sessions")
			if e == nil {
				for si := 0; si < count; si++ {
					s, e := item(sessions, si)
					if e != nil {
						continue
					}
					if ready(s, 0) == nil {
						if id, err := c.identify(s); err == nil && id == old.id {
							c.adopt(app, conn, s, id, old.owned, old.lock)
							s.release()
							sessions.release()
							conn.release()
							conns.release()
							return true
						}
					}
					s.release()
				}
				sessions.release()
			}
			conn.release()
		}
		conns.release()
	}
	return false
}
func (c *controller) check() error {
	b := c.binding
	if b == nil {
		return fail("NOT_CONNECTED", "尚未连接。请先调用 sap_list_connections，再调用 sap_connect_existing。")
	}
	e := ready(b.sess, 8*time.Second)
	if e == nil {
		var id identity
		id, e = c.identify(b.sess)
		if e == nil {
			if id == b.id {
				return nil
			}
			c.drop()
			return fail("SESSION_CHANGED", "会话身份已变化，已解除绑定。请重新选择窗口。")
		}
	}
	if disconnected(e) {
		if c.recoverBinding() {
			return nil
		}
		c.drop()
	}
	return e
}
func (c *controller) disconnect() (Result, error) {
	b := c.binding
	if b == nil {
		return Result{"disconnected": false, "reason": "没有活动连接"}, nil
	}
	if !b.owned {
		c.drop()
		return Result{"disconnected": true, "closed": false}, nil
	}
	if e := c.check(); e != nil {
		return nil, e
	}
	b = c.binding
	defer c.drop()
	if e := do(b.conn, call, "CloseSession", b.id.id); e != nil {
		return Result{"disconnected": true, "closed": false}, e
	}
	return Result{"disconnected": true, "closed": true}, nil
}
