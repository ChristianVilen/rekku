package push

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLoadPanelRecordMovesTheOldFiles(t *testing.T) {
	const (
		oldChannels = `{"production": "prod-old", "sandbox": "sandbox-old"}`
		oldRunning  = `{"started": "2026-12-17T08:00:00Z", "devices": {"A": "production"}}`
	)
	channels := map[string]string{"production": "prod-old", "sandbox": "sandbox-old"}
	running := &panelRun{
		Started: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC),
		Devices: map[string]string{"A": "production"},
	}

	tests := []struct {
		name      string
		files     map[string]string // file name -> content
		want      panelRecord
		wantFiles []string // the files in the state directory after the load
	}{
		{
			name: "neither old file",
			want: panelRecord{},
		},
		{
			name:      "old channels only",
			files:     map[string]string{oldPanelChannelsFile: oldChannels},
			want:      panelRecord{Channels: channels},
			wantFiles: []string{panelRecordFile},
		},
		{
			name:      "old channels and a running panel",
			files:     map[string]string{oldPanelChannelsFile: oldChannels, oldPanelRunningFile: oldRunning},
			want:      panelRecord{Channels: channels, Running: running},
			wantFiles: []string{panelRecordFile},
		},
		{
			name: "corrupt old channels file",
			files: map[string]string{
				oldPanelChannelsFile: `{"production": 5, "sandbox": "sandbox-old"}`,
				oldPanelRunningFile:  oldRunning,
			},
			want:      panelRecord{Running: running},
			wantFiles: []string{panelRecordFile},
		},
		{
			name:      "corrupt old running file",
			files:     map[string]string{oldPanelChannelsFile: oldChannels, oldPanelRunningFile: `{"started": `},
			want:      panelRecord{Channels: channels},
			wantFiles: []string{panelRecordFile},
		},
		{
			name: "the new file wins",
			files: map[string]string{
				panelRecordFile:      `{"channels": {"production": "prod-new"}}`,
				oldPanelChannelsFile: oldChannels,
			},
			want:      panelRecord{Channels: map[string]string{"production": "prod-new"}},
			wantFiles: []string{oldPanelChannelsFile, panelRecordFile},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := loadPanelRecord(dir)
			if err != nil {
				t.Fatalf("loadPanelRecord: %v", err)
			}
			wantSameRecord(t, got, tc.want)

			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var files []string
			for _, e := range entries {
				files = append(files, e.Name())
			}
			if !slices.Equal(files, tc.wantFiles) {
				t.Errorf("files after the load = %v, want %v", files, tc.wantFiles)
			}

			// The next start reads the same record from panel.json.
			again, err := loadPanelRecord(dir)
			if err != nil {
				t.Fatalf("second loadPanelRecord: %v", err)
			}
			wantSameRecord(t, again, tc.want)
		})
	}
}

func wantSameRecord(t *testing.T, got, want panelRecord) {
	t.Helper()
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("record =\n%s\nwant\n%s", gotJSON, wantJSON)
	}
}
