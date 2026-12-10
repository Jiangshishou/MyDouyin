package readfrog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const sessionFileName = "readfrog-session.json"

// SessionData persists the user's Read Frog authentication and model selection
// inside the app's profile directory (separate from settings.json).
type SessionData struct {
	SessionToken   string            `json:"sessionToken,omitempty"`
	UserID         string            `json:"userId,omitempty"`
	Email          string            `json:"email,omitempty"`
	Name           string            `json:"name,omitempty"`
	SelectedModel  string            `json:"selectedModel,omitempty"`
	ModelTier      string            `json:"modelTier,omitempty"`
	ModelReasoning map[string]string `json:"modelReasoning,omitempty"`
}

func normalizeSessionData(data SessionData) SessionData {
	data.SessionToken = ExtractSessionToken(data.SessionToken)
	data.SelectedModel = strings.TrimSpace(data.SelectedModel)
	data.ModelTier = strings.TrimSpace(data.ModelTier)
	if len(data.ModelReasoning) > 0 {
		cleaned := make(map[string]string, len(data.ModelReasoning))
		for k, v := range data.ModelReasoning {
			mk := strings.TrimSpace(k)
			mv := strings.ToLower(strings.TrimSpace(v))
			if mk != "" && mv != "" {
				cleaned[mk] = mv
			}
		}
		if len(cleaned) == 0 {
			data.ModelReasoning = nil
		} else {
			data.ModelReasoning = cleaned
		}
	}
	return data
}

func SessionPath(profileDir string) string {
	dir := strings.TrimSpace(profileDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, sessionFileName)
}

func LoadSession(profileDir string) (SessionData, error) {
	path := SessionPath(profileDir)
	if path == "" {
		return SessionData{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SessionData{}, nil
		}
		return SessionData{}, err
	}
	var data SessionData
	if err := json.Unmarshal(raw, &data); err != nil {
		return SessionData{}, err
	}
	return normalizeSessionData(data), nil
}

func SaveSession(profileDir string, data SessionData) error {
	path := SessionPath(profileDir)
	if path == "" {
		return nil
	}
	data = normalizeSessionData(data)
	if data.SessionToken == "" && data.SelectedModel == "" && data.Email == "" && data.Name == "" && data.ModelTier == "" && len(data.ModelReasoning) == 0 {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func ClearSession(profileDir string) error {
	path := SessionPath(profileDir)
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
