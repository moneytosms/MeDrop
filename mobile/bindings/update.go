package bindings

import (
	"encoding/json"
	"net/http"
)

// NewerVersion is the version of a release above current, or "" when there is
// none. It contacts GitHub.
func (s *Session) NewerVersion(current string) (string, error) {
	body, err := json.Marshal(map[string]string{"current": current})
	if err != nil {
		return "", err
	}
	raw, err := s.callResponse(s.ctx, http.MethodPost, "update", string(body), homeReplyLimit, profileTimeout)
	if err != nil {
		return "", err
	}
	var reply struct {
		Version string `json:"version"`
	}
	err = json.Unmarshal(raw, &reply)
	return reply.Version, err
}
