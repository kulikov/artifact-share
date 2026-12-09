package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/kulikov/artifact-share/internal/errs"
)

const (
	maxSliceChars     = 30_000
	maxSliceJSONChars = 36_000
	downloadTTL       = 15 * time.Minute
	downloadKeyLabel  = "artifact-share-download"
	downloadNotFound  = "download link not found"
)

type Download struct {
	Filename string
	Content  string
}

func derivedKey(sessionKey, label string) []byte {
	mac := hmac.New(sha256.New, []byte(sessionKey))
	mac.Write([]byte(label))
	return mac.Sum(nil)
}

func (s *Service) downloadSignature(id string, version int, exp int64) []byte {
	mac := hmac.New(sha256.New, s.downloadKey)
	mac.Write([]byte(id + "|" + strconv.Itoa(version) + "|" + strconv.FormatInt(exp, 10)))
	return mac.Sum(nil)
}

func (s *Service) downloadURL(id string, version int) string {
	exp := time.Now().Add(downloadTTL).Unix()
	return s.baseURL + "/dl/" + id + "/" + strconv.Itoa(version) +
		"?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + hex.EncodeToString(s.downloadSignature(id, version, exp))
}

func (s *Service) DownloadContent(ctx context.Context, id string, version int, exp, sig string) (*Download, error) {
	expiresAt, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > expiresAt {
		return nil, errs.NewNotFoundErrorf(downloadNotFound)
	}
	given, err := hex.DecodeString(sig)
	if err != nil || !hmac.Equal(given, s.downloadSignature(id, version, expiresAt)) {
		return nil, errs.NewNotFoundErrorf(downloadNotFound)
	}

	v, err := s.artifacts.GetVersion(ctx, id, &version)
	if err != nil {
		return nil, err
	}
	return &Download{Filename: slug(v.CurrentTitle) + "-v" + strconv.Itoa(v.Version) + ".html", Content: v.Content}, nil
}

func sliceChars(content string, offset int) (slice string, nextOffset *int) {
	runes := []rune(content)

	end, jsonChars := offset, 0
	for end < len(runes) && end-offset < maxSliceChars {
		jsonChars += jsonEscapedLen(runes[end])
		if jsonChars > maxSliceJSONChars {
			break
		}
		end++
	}

	if end < len(runes) {
		nextOffset = &end
	}
	return string(runes[offset:end]), nextOffset
}

func jsonEscapedLen(r rune) int {
	switch {
	case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t':
		return 2
	case r < 0x20 || r == '\u2028' || r == '\u2029':
		return 6
	default:
		return 1
	}
}
