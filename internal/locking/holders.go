// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package locking

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	lockFileSuffix   = ".lock"
	holderFileSuffix = ".holder"
	tempFileSuffix   = ".tmp"
)

var errProcessNotRunning = errors.New("process is not running")

// processStart identifies a process instance: id differs between processes
// that reuse a process ID.
type processStart struct {
	id   string
	time time.Time
}

// holderRecord never takes part in a locking decision: a reused process ID
// can at worst produce a misleading holder in an in-use error.
type holderRecord struct {
	Command string    `json:"command"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
	StartID string    `json:"startId"`
}

func holderPrefix(lockPath string) string {
	return strings.TrimSuffix(lockPath, lockFileSuffix) + "."
}

// writeHolderRecord publishes the record with a rename, so readers never see
// a partial record.
func writeHolderRecord(lockPath string, record holderRecord, sticky bool) (string, error) {
	content, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(
		filepath.Dir(lockPath),
		fmt.Sprintf("%s%d-*%s", filepath.Base(holderPrefix(lockPath)), record.PID, tempFileSuffix),
	)
	if err != nil {
		return "", err
	}
	tempPath := temp.Name()
	_, err = temp.Write(content)
	if err == nil && sticky {
		err = temp.Chmod(filePerm | os.ModeSticky)
	}
	err = errors.Join(err, temp.Close())
	path := strings.TrimSuffix(tempPath, tempFileSuffix) + holderFileSuffix
	if err == nil {
		err = os.Rename(tempPath, path)
	}
	if err != nil {
		_ = os.Remove(tempPath)
		return "", err
	}

	return path, nil
}

// liveHolders returns the holders recorded for lockPath whose processes still
// run, and removes the records of ended processes.
func (s *system) liveHolders(lockPath string) []Holder {
	entries, err := os.ReadDir(filepath.Dir(lockPath))
	if err != nil {
		return nil
	}
	prefix := filepath.Base(holderPrefix(lockPath))

	var holders []Holder
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, holderFileSuffix) {
			continue
		}
		path := filepath.Join(filepath.Dir(lockPath), name)
		record, err := readHolderRecord(path)
		if err == nil && !s.running(record) {
			err = errInvalidRecord
		}
		if errors.Is(err, errInvalidRecord) {
			_ = os.Remove(path)
		}
		if err != nil {
			continue
		}
		holders = append(holders, Holder{
			Command: record.Command, PID: record.PID, Started: record.Started,
		})
	}
	slices.SortFunc(holders, func(a, b Holder) int {
		return a.Started.Compare(b.Started)
	})

	return holders
}

var errInvalidRecord = errors.New("invalid holder record")

func readHolderRecord(path string) (holderRecord, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return holderRecord{}, err
	}
	var record holderRecord
	if err := json.Unmarshal(content, &record); err != nil || record.PID <= 0 {
		return holderRecord{}, errInvalidRecord
	}

	return record, nil
}

func (s *system) running(record holderRecord) bool {
	start, err := s.processStart(record.PID)
	if errors.Is(err, errProcessNotRunning) {
		return false
	}
	if err != nil || record.StartID == "" {
		return true
	}

	return start.id == record.StartID
}
