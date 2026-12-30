package push

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"time"

	"rekku/internal/atomicfile"
)

const (
	panelRecordFile = "panel.json"
	// The files of an older server. loadPanelRecord moves them into
	// panel.json.
	oldPanelChannelsFile = "panel-channels.json"
	oldPanelRunningFile  = "panel-running.json"
)

// panelRecord is the content of panel.json in the state directory. The
// server keeps it over a restart, because a second start makes a second
// panel on the phone, and a panel takes its updates only from the channel
// that its start named.
type panelRecord struct {
	// Channels maps an APNs environment, "production" or "sandbox", to the
	// ID of its broadcast channel. A channel works only in the environment
	// that created it. The next panel uses the same channel.
	Channels map[string]string `json:"channels"`
	// Running is the panel that runs, or nil.
	Running *panelRun `json:"running,omitempty"`
}

// panelRun is the running panel.
type panelRun struct {
	Started time.Time `json:"started"`
	// Devices maps the ID of each device that shows the panel to the APNs
	// environment of the channel that its panel listens to. It is empty
	// while the panel runs but each device lost its panel and waits for a
	// new start.
	Devices map[string]string `json:"devices"`
	// Tokens maps the ID of each device in Devices to the last push-to-start
	// token that the device reported. A phone that is paired again gets a new
	// device ID, and only its token shows that it has the panel already.
	Tokens map[string]string `json:"tokens,omitempty"`
	// Dismissed has the devices in Devices whose app reported that the panel
	// is gone, because the owner removed it. It is in the file because the app
	// reports again only when the owner opens it, which can be hours after a
	// restart of the server.
	Dismissed map[string]bool `json:"dismissed,omitempty"`
}

func newPanelRun(started time.Time) *panelRun {
	return &panelRun{Started: started, Devices: map[string]string{}, Tokens: map[string]string{}, Dismissed: map[string]bool{}}
}

func (r *panelRun) drop(deviceID string) {
	delete(r.Devices, deviceID)
	delete(r.Tokens, deviceID)
	delete(r.Dismissed, deviceID)
}

// move gives the panel of the device from to the device to.
func (r *panelRun) move(from, to string) {
	r.Devices[to], r.Tokens[to] = r.Devices[from], r.Tokens[from]
	r.setDismissed(to, r.Dismissed[from])
	r.drop(from)
}

// setDismissed reports whether the record changed.
func (r *panelRun) setDismissed(deviceID string, dismissed bool) bool {
	if r.Dismissed[deviceID] == dismissed {
		return false
	}
	if dismissed {
		r.Dismissed[deviceID] = true
	} else {
		delete(r.Dismissed, deviceID)
	}
	return true
}

// dropEnv removes the panels that listen to the channel of env.
func (r *panelRun) dropEnv(env string) {
	for id, e := range r.Devices {
		if e == env {
			r.drop(id)
		}
	}
}

// deviceWithToken returns the ID of the device whose panel belongs to the
// push-to-start token, or "".
func (r *panelRun) deviceWithToken(token string) string {
	for id := range r.Devices {
		if token != "" && r.Tokens[id] == token {
			return id
		}
	}
	return ""
}

// shown reports whether a device shows the panel.
func (r panelRecord) shown() bool {
	return r.Running != nil && len(r.Running.Devices) > 0
}

func (r panelRecord) clone() panelRecord {
	c := panelRecord{Channels: maps.Clone(r.Channels)}
	if r.Running != nil {
		c.Running = &panelRun{
			Started:   r.Running.Started,
			Devices:   maps.Clone(r.Running.Devices),
			Tokens:    maps.Clone(r.Running.Tokens),
			Dismissed: maps.Clone(r.Running.Dismissed),
		}
	}
	return c
}

// normalized returns a copy of r with its maps made, and without a panel
// that listens to a channel that r does not have, because no push can reach
// that panel.
func (r panelRecord) normalized() panelRecord {
	r = r.clone()
	if r.Channels == nil {
		r.Channels = map[string]string{}
	}
	if r.Running != nil {
		if r.Running.Devices == nil {
			r.Running.Devices = map[string]string{}
		}
		if r.Running.Tokens == nil {
			r.Running.Tokens = map[string]string{}
		}
		if r.Running.Dismissed == nil {
			r.Running.Dismissed = map[string]bool{}
		}
		for _, env := range r.Running.Devices {
			if r.Channels[env] == "" {
				r.Running.dropEnv(env)
			}
		}
	}
	return r
}

// loadPanelRecord reads panel.json in dir. If the file does not exist, it
// moves the files of an older server into it.
func loadPanelRecord(dir string) (panelRecord, error) {
	data, err := os.ReadFile(filepath.Join(dir, panelRecordFile))
	if errors.Is(err, fs.ErrNotExist) {
		return migratePanelRecord(dir)
	}
	if err != nil {
		return panelRecord{}, err
	}
	var r panelRecord
	if err := json.Unmarshal(data, &r); err != nil {
		return panelRecord{}, fmt.Errorf("%s is corrupt: %w", panelRecordFile, err)
	}
	return r, nil
}

// migratePanelRecord builds the record from panel-channels.json and
// panel-running.json, the files of an older server, writes it to panel.json,
// and removes the old files. A corrupt old file counts as empty. If the
// record cannot be written, the old files stay, and the error comes with the
// record.
func migratePanelRecord(dir string) (panelRecord, error) {
	var r panelRecord
	hasChannels, err := readOldPanelFile(dir, oldPanelChannelsFile, &r.Channels)
	if err != nil {
		return panelRecord{}, err
	}
	hasRunning, err := readOldPanelFile(dir, oldPanelRunningFile, &r.Running)
	if err != nil {
		return panelRecord{}, err
	}
	if !hasChannels && !hasRunning {
		return r, nil
	}
	if err := savePanelRecord(filepath.Join(dir, panelRecordFile), r); err != nil {
		return r, err
	}
	for _, name := range []string{oldPanelChannelsFile, oldPanelRunningFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("cannot remove the panel file of an older server", "file", name, "err", err)
		}
	}
	slog.Info("the panel files of an older server moved into "+panelRecordFile, "channels", len(r.Channels), "running", r.Running != nil)
	return r, nil
}

// readOldPanelFile decodes the file name in dir into v, and reports whether
// the file exists. A corrupt file leaves v as it was.
func readOldPanelFile[T any](dir, name string, v *T) (bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var decoded T
	if err := json.Unmarshal(data, &decoded); err != nil {
		slog.Warn("the panel file of an older server is corrupt; the server does not use it", "file", name, "err", err)
		return true, nil
	}
	*v = decoded
	return true, nil
}

func savePanelRecord(path string, r panelRecord) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(data, '\n'))
}
