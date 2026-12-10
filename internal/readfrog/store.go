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
	SessionToken  string `json:"sessionToken,omitempty"`
	UserID        string `json:"userId,omitempty"`
	Email         string `json:"email,omitempty"`
	Name          string `json:"name,omitempty"`
	SelectedModel string `json:"selectedModel,omitempty"`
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
	data.SessionToken = ExtractSessionToken(data.SessionToken)
	data.SelectedModel = strings.TrimSpace(data.SelectedModel)
	return data, nil
}

func SaveSession(profileDir string, data SessionData) error {
	path := SessionPath(profileDir)
	if path == "" {
		return nil
	}
	data.SessionToken = ExtractSessionToken(data.SessionToken)
	data.SelectedModel = strings.TrimSpace(data.SelectedModel)
	if data.SessionToken == "" && data.SelectedModel == "" && data.Email == "" && data.Name == "" {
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
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
