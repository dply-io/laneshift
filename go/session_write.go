package laneshift

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// SessionWrite is one request's changes to a stored session. Only the named keys change; every other value is
// copied byte for byte from what PHP stored, so objects and number types survive.
//
// It writes whatever it is given, PHP's login key included: the key names must come from your code, never from a
// request.
type SessionWrite struct {
	// Existing says the session was found when the request started. Such a session is never created again: if PHP
	// destroyed it meanwhile (logout, expiry), the write does nothing.
	Existing bool
	// Base is the payload a new session starts from ([Session.Raw] of the id it replaces), or nil.
	Base []byte
	// Set holds top-level keys to store: the values encoding/json decodes to (with UseNumber, to keep integers).
	Set map[string]any
	// Remove holds top-level keys to delete.
	Remove []string
	// Errors, when not nil, stores the validation errors as Laravel does for the serialization in use.
	Errors ErrorBags
	// Replace drops everything stored before applying Set: the session was flushed.
	Replace bool
	// UserID, IP and UserAgent fill the columns of the database store.
	UserID, IP, UserAgent string
}

// ParseErrors reads the session's "errors" value: a ViewErrorBag, or its JSON form.
func ParseErrors(v any) ErrorBags {
	if m, ok := v.(map[string]any); ok {
		v = inertiaNormJSON(m)
	}
	return parseErrors(v)
}

// Write stores changes to the session id, for the redis and database drivers, and extends its lifetime.
func (m *SessionManager) Write(ctx context.Context, id string, w SessionWrite) error {
	if err := m.writable(id); err != nil {
		return err
	}
	base := w.Base
	if w.Existing && len(w.Set) == 0 && len(w.Remove) == 0 && w.Errors == nil && !w.Replace {
		return m.touch(ctx, id) // nothing to change, so nothing to overwrite
	}
	if w.Existing {
		var err error
		if m.Cfg.Driver == "redis" {
			base, err = m.readRedis(ctx, id)
		} else {
			base, err = m.readDB(ctx, id)
		}
		if errors.Is(err, ErrNoSession) {
			return nil // destroyed or expired since the request read it
		}
		if err != nil {
			return err
		}
	}
	if w.Replace {
		base = nil
	}
	payload, err := m.splice(base, w)
	if err != nil {
		return err
	}
	if m.Cfg.Driver == "redis" {
		// The cache store serializes the session string a second time.
		if payload, err = PHPSerialize(string(payload)); err != nil {
			return err
		}
		if w.Existing {
			// XX: a logout between the read and here wins
			return m.Redis.SetXX(ctx, m.Prefix+id, payload, m.lifetime()).Err()
		}
		return m.Redis.SetNX(ctx, m.Prefix+id, payload, m.lifetime()).Err()
	}
	var user any
	if w.UserID != "" {
		user = w.UserID
		if n, err := strconv.ParseInt(w.UserID, 10, 64); err == nil {
			user = n
		}
	}
	args := []any{base64.StdEncoding.EncodeToString(payload), m.now().Unix(), user, w.IP, w.UserAgent, id}
	query := "INSERT INTO " + m.Cfg.Table + " (payload, last_activity, user_id, ip_address, user_agent, id) VALUES (" +
		m.ph(1) + ", " + m.ph(2) + ", " + m.ph(3) + ", " + m.ph(4) + ", " + m.ph(5) + ", " + m.ph(6) + ")"
	if w.Existing { // UPDATE never recreates a destroyed session
		query = "UPDATE " + m.Cfg.Table + " SET payload = " + m.ph(1) + ", last_activity = " + m.ph(2) + ", user_id = " + m.ph(3) +
			", ip_address = " + m.ph(4) + ", user_agent = " + m.ph(5) + " WHERE id = " + m.ph(6)
	}
	_, err = m.DB.ExecContext(ctx, query, args...)
	return err
}

// touch extends the session's lifetime.
func (m *SessionManager) touch(ctx context.Context, id string) error {
	if m.Cfg.Driver == "redis" {
		return m.Redis.Expire(ctx, m.Prefix+id, m.lifetime()).Err()
	}
	_, err := m.DB.ExecContext(ctx, "UPDATE "+m.Cfg.Table+" SET last_activity = "+m.ph(1)+" WHERE id = "+m.ph(2), m.now().Unix(), id)
	return err
}

// Destroy deletes the session, as PHP's logout and id regeneration do.
func (m *SessionManager) Destroy(ctx context.Context, id string) error {
	if !validSessionID(id) {
		return nil
	}
	if err := m.writable(id); err != nil {
		return err
	}
	if m.Cfg.Driver == "redis" {
		return m.Redis.Del(ctx, m.Prefix+id).Err()
	}
	_, err := m.DB.ExecContext(ctx, "DELETE FROM "+m.Cfg.Table+" WHERE id = "+m.ph(1), id)
	return err
}

// DestroyOthers deletes the user's other sessions. Only the database store can find them; with redis,
// AuthenticateSession's password check is what ends them.
func (m *SessionManager) DestroyOthers(ctx context.Context, userID, keep string) error {
	if m.Cfg.Driver != "database" {
		return nil
	}
	if err := m.writable(keep); err != nil {
		return err
	}
	_, err := m.DB.ExecContext(ctx, "DELETE FROM "+m.Cfg.Table+" WHERE user_id = "+m.ph(1)+" AND id <> "+m.ph(2), userID, keep)
	return err
}

func (m *SessionManager) writable(id string) error {
	switch {
	case m.Cfg.Encrypt:
		return errors.New("laneshift: writing encrypted sessions is not supported")
	case !validSessionID(id):
		return errors.New("laneshift: not a session id")
	case m.Cfg.Driver == "redis" && m.Redis != nil:
		return nil
	case m.Cfg.Driver == "database" && m.DB != nil && identOK(m.Cfg.Table):
		return nil
	}
	return fmt.Errorf("laneshift: cannot write sessions with the %q driver", m.Cfg.Driver)
}

// splice applies the changes to a serialized session, leaving every other value's bytes alone.
func (m *SessionManager) splice(base []byte, w SessionWrite) ([]byte, error) {
	base = bytes.TrimSpace(base)
	isJSON := m.Cfg.Serialization == "json"
	if len(base) > 0 {
		isJSON = base[0] == '{'
	}
	set := make(map[string]any, len(w.Set)+1)
	for k, v := range w.Set {
		set[k] = v
	}
	drop := map[string]bool{}
	for _, k := range w.Remove {
		drop[k] = true
	}
	if w.Errors != nil {
		if isJSON {
			bags := map[string]any{}
			for name, fields := range w.Errors {
				bags[name] = map[string]any{"format": ":message", "messages": fields}
			}
			set["errors"] = bags
		} else {
			set["errors"] = viewErrorBag(w.Errors)
		}
	}

	if isJSON {
		data := map[string]json.RawMessage{}
		if len(base) > 0 {
			if err := json.Unmarshal(base, &data); err != nil {
				return nil, fmt.Errorf("laneshift: bad json session: %w", err)
			}
		}
		for k := range drop {
			delete(data, k)
		}
		for k, v := range set {
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			data[k] = raw
		}
		return json.Marshal(data)
	}

	var out bytes.Buffer
	n := 0
	add := func(k string, v any) error {
		key, err := phpArrayKey(k)
		if err != nil {
			return err
		}
		raw, ok := v.([]byte)
		if !ok {
			if o, isObject := v.(*Object); isObject {
				v = remangle(o)
			} else {
				v = phpify(v)
			}
			if raw, err = PHPSerialize(v); err != nil {
				return err
			}
		}
		out.Write(key)
		out.Write(raw)
		n++
		return nil
	}
	if len(base) > 0 {
		p := &phpParser{b: base}
		head := bytes.IndexByte(base, '{')
		if head < 0 || !bytes.HasPrefix(base, []byte("a:")) {
			return nil, errors.New("laneshift: session payload is not an array")
		}
		for p.pos = head + 1; p.pos < len(base) && base[p.pos] != '}'; {
			key, err := p.value()
			if err != nil {
				return nil, err
			}
			start := p.pos
			if _, err := p.value(); err != nil {
				return nil, err
			}
			name := fmt.Sprint(key)
			if _, replaced := set[name]; replaced || drop[name] {
				continue
			}
			if err := add(name, base[start:p.pos]); err != nil {
				return nil, err
			}
		}
	}
	for k, v := range set {
		if err := add(k, v); err != nil {
			return nil, err
		}
	}
	return []byte("a:" + strconv.Itoa(n) + ":{" + out.String() + "}"), nil
}

// phpArrayKey serializes an array key as PHP does: a decimal integer string is an int.
func phpArrayKey(k string) ([]byte, error) {
	if n, err := strconv.ParseInt(k, 10, 64); err == nil && strconv.FormatInt(n, 10) == k {
		return PHPSerialize(n)
	}
	return PHPSerialize(k)
}
