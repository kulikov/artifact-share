package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const (
	sessionCookie    = "__Host-artifact_share_session"
	stateCookie      = "__Host-artifact_share_oauth_state"
	returnCookie     = "__Host-artifact_share_return"
	BrowserCookie    = "__Host-artifact_share_browser"
	memberHintCookie = "__Host-artifact_share_member_hint"
	flashCookie      = "__Secure-artifact_share_flash"
	stateTTL         = 10 * time.Minute
	browserMaxAge    = 400 * 24 * 60 * 60
	memberHintMaxAge = 365 * 24 * 60 * 60
	flashMaxAge      = 60
)

const (
	typSession = "session"
	typState   = "state"
	typReturn  = "return"
	typConsent = "consent"
	typFlash   = "flash"
)

type signedHead struct {
	Typ string `json:"typ"`
	Exp int64  `json:"exp"`
}

type sessionClaims struct {
	signedHead
	Email string `json:"email"`
	Name  string `json:"name"`
}

type valueClaims struct {
	signedHead
	Value string `json:"value"`
}

type consentClaims struct {
	signedHead
	Email    string `json:"email"`
	ClientID string `json:"clientId"`
}

func sign(payload, key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func verify(token string, key []byte) ([]byte, bool) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, false
	}
	return payload, true
}

func head(typ string, ttl time.Duration) signedHead {
	return signedHead{Typ: typ, Exp: time.Now().Add(ttl).Unix()}
}

func (s *Service) encode(claims any) string {
	payload, _ := json.Marshal(claims)
	return sign(payload, []byte(s.cfg.Session.Key))
}

func (s *Service) decode(token, typ string, out any) bool {
	payload, ok := verify(token, []byte(s.cfg.Session.Key))
	if !ok {
		return false
	}

	var h signedHead
	if err := json.Unmarshal(payload, &h); err != nil || h.Typ != typ || time.Now().Unix() >= h.Exp {
		return false
	}
	return json.Unmarshal(payload, out) == nil
}

func (s *Service) encodeSession(email, name string, ttl time.Duration) string {
	return s.encode(sessionClaims{signedHead: head(typSession, ttl), Email: email, Name: name})
}

func (s *Service) decodeSession(token string) (*sessionClaims, bool) {
	var c sessionClaims
	if !s.decode(token, typSession, &c) || c.Email == "" {
		return nil, false
	}
	return &c, true
}

func (s *Service) encodeValue(typ, value string) string {
	return s.encode(valueClaims{signedHead: head(typ, stateTTL), Value: value})
}

func (s *Service) decodeValue(token, typ string) (string, bool) {
	var c valueClaims
	if !s.decode(token, typ, &c) {
		return "", false
	}
	return c.Value, true
}

func (s *Service) SignConsent(email, clientID string, ttl time.Duration) string {
	return s.encode(consentClaims{signedHead: head(typConsent, ttl), Email: email, ClientID: clientID})
}

func (s *Service) VerifyConsent(token, email, clientID string) bool {
	var c consentClaims
	return s.decode(token, typConsent, &c) && c.Email == email && c.ClientID == clientID
}

func BrowserID(r *http.Request) (string, bool) {
	c, err := r.Cookie(BrowserCookie)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

func (s *Service) EnsureBrowserCookie(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := BrowserID(r); !ok {
			if err := s.setNewBrowserCookie(w); err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) setNewBrowserCookie(w http.ResponseWriter) error {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	s.setCookie(w, BrowserCookie, base64.RawURLEncoding.EncodeToString(b), browserMaxAge)
	return nil
}

func HasMemberHint(r *http.Request) bool {
	_, err := r.Cookie(memberHintCookie)
	return err == nil
}

func (s *Service) SetFlash(w http.ResponseWriter, path, value string) {
	s.setPathCookie(w, flashCookie, s.encodeValue(typFlash, value), path, flashMaxAge)
}

func (s *Service) TakeFlash(w http.ResponseWriter, r *http.Request, path string) (string, bool) {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return "", false
	}
	s.setPathCookie(w, flashCookie, "", path, -1)
	return s.decodeValue(c.Value, typFlash)
}

func (s *Service) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	s.setPathCookie(w, name, value, "/", maxAge)
}

func (s *Service) setPathCookie(w http.ResponseWriter, name, value, path string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Service) deleteCookie(w http.ResponseWriter, name string) {
	s.setCookie(w, name, "", -1)
}
