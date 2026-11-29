package service

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/akhilrex/podgrab/db"
)

const plexRefreshTimeout = 10 * time.Second

// plexHTTPClient is the only client used for the Plex library refresh.
// Tests replace it. Episode downloads keep using httpClient.
var plexHTTPClient = &http.Client{
	Timeout: plexRefreshTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("plex redirect limit")
		}
		// The token is scoped to the server we were configured to call.
		if len(via) > 0 && req.URL.Host != via[0].URL.Host {
			req.Header.Del("X-Plex-Token")
		}
		return nil
	},
}

// notifyPlexAfterSavedEpisodes asks Plex to scan after a download job saved
// at least one episode. It never changes download status and never returns
// an error to the caller.
func notifyPlexAfterSavedEpisodes(saved int) {
	if saved <= 0 {
		return
	}
	setting := db.GetOrCreateSetting()
	baseURL, token, section, ready, incomplete := parsePlexSettings(setting)
	if incomplete {
		Logger.Warnw("Plex settings are incomplete")
		return
	}
	if !ready {
		return
	}

	refreshURL := baseURL + "/library/sections/" + section + "/refresh"
	req, err := http.NewRequest(http.MethodGet, refreshURL, nil)
	if err != nil {
		logPlexFailure(token, err)
		return
	}
	req.Header.Set("X-Plex-Token", token)
	// force=1 makes Plex reread tags on files it already knows. A plain scan
	// leaves the old album split in place. The token stays in the header.
	req.URL.RawQuery = "force=1"

	resp, err := plexHTTPClient.Do(req)
	if err != nil {
		logPlexFailure(token, err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		Logger.Errorw("Plex library refresh failed", "status", resp.StatusCode)
	}
}

func logPlexFailure(token string, err error) {
	Logger.Errorw("Plex library refresh failed", "error", redactSecret(err.Error(), token))
}

func redactSecret(message, secret string) string {
	if secret == "" {
		return message
	}
	return strings.ReplaceAll(message, secret, "[redacted]")
}

// parsePlexSettings reports whether a refresh should be sent.
// All three values empty is the normal unset state. Any other partial or
// unusable combination is incomplete and must not trigger a request.
func parsePlexSettings(setting *db.Setting) (baseURL, token, section string, ready, incomplete bool) {
	if setting == nil {
		return "", "", "", false, false
	}
	baseURL = strings.TrimRight(strings.TrimSpace(setting.PlexBaseURL), "/")
	token = strings.TrimSpace(setting.PlexToken)
	section = strings.TrimSpace(setting.PlexSectionID)

	filled := 0
	if baseURL != "" {
		filled++
	}
	if token != "" {
		filled++
	}
	if section != "" {
		filled++
	}
	if filled == 0 {
		return "", "", "", false, false
	}
	if filled < 3 || !plexSectionID(section) || !plexBaseURL(baseURL) {
		return "", "", "", false, true
	}
	return baseURL, token, section, true, false
}

func plexSectionID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func plexBaseURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	return parsed.User == nil
}
