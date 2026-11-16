package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
)

// readMetaLine reads the metadata used by List. Preserved from the old exec file.
func readMetaLine(path string) (sessionMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return sessionMeta{}, err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return sessionMeta{}, err
	}
	var env envelope
	if err := json.Unmarshal(bytes.TrimSpace(line), &env); err != nil {
		return sessionMeta{}, err
	}
	if env.Type != "session_meta" {
		return sessionMeta{}, errors.New("codex: first line is not session_meta")
	}
	var meta sessionMeta
	if err := json.Unmarshal(env.Payload, &meta); err != nil {
		return sessionMeta{}, err
	}
	return meta, nil
}
