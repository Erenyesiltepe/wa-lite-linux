package app

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types/events"
)

// App state is what WhatsApp keeps in step between the phone and its linked
// devices: pins, archive, deletions, favourite stickers. It comes in
// collections, each a chain of patches checked by a running hash. When that
// hash stops matching, a collection stays broken (nothing in it syncs in
// either direction) until the phone sends a fresh copy.

var syncedCollections = []appstate.WAPatchName{appstate.WAPatchRegularHigh, appstate.WAPatchRegular, appstate.WAPatchRegularLow}

// appStateMarker records that a collection was fully synced once. Bump the
// version when a new kind of synced state is handled, so existing installs
// fetch it again (v3: deleted messages, favourite stickers).
func appStateMarker(name appstate.WAPatchName) string {
	return filepath.Join(DataDir(), "appstate-v3-"+string(name))
}

// syncAppState pulls each collection in full once; later changes arrive as events.
func (a *App) syncAppState() {
	cli := a.client()
	if cli == nil {
		return
	}
	for _, name := range syncedCollections {
		if fileExists(appStateMarker(name)) {
			continue
		}
		// a failure is reported as AppStateSyncError too, which starts a recovery
		if err := cli.FetchAppState(context.Background(), name, true, false); err != nil {
			log.Printf("fetch app state %s: %v", name, err)
		}
	}
}

// recoverAppState asks the phone for a fresh copy of a collection whose hash
// no longer matches. The reply ends in AppStateSyncComplete.
func (a *App) recoverAppState(e *events.AppStateSyncError) {
	if !errors.Is(e.Error, appstate.ErrMismatchingLTHash) && !errors.Is(e.Error, appstate.ErrMismatchingPatchMAC) {
		return
	}
	cli := a.client()
	if cli == nil {
		return
	}
	if !e.FullSync { // a full sync is cheaper and may be enough; if not, it reports back here
		if err := cli.FetchAppState(context.Background(), e.Name, true, false); err != nil {
			log.Printf("refetch app state %s: %v", e.Name, err)
		}
		return
	}
	a.pendMu.Lock()
	wait := time.Since(a.asked[e.Name]) < 10*time.Minute
	if !wait {
		a.asked[e.Name] = time.Now()
	}
	a.pendMu.Unlock()
	if wait {
		return
	}
	_, err := cli.SendPeerMessage(context.Background(), whatsmeow.BuildAppStateRecoveryRequest(e.Name))
	log.Printf("asked the phone to recover app state %s: err=%v", e.Name, err)
}

// appStateSynced runs when a collection is whole again: changes made while it
// was broken are sent now.
func (a *App) appStateSynced(name appstate.WAPatchName) {
	log.Printf("app state %s synced", name)
	os.WriteFile(appStateMarker(name), nil, 0o600)
	a.pendMu.Lock()
	waiting := a.pending[name]
	delete(a.pending, name)
	a.pendMu.Unlock()
	for _, c := range waiting {
		a.push(c)
	}
}

// stateChange is a change on its way to the phone.
type stateChange struct {
	p     appstate.PatchInfo
	tries int
}

const maxStateTries = 3

func (a *App) pushState(p appstate.PatchInfo) { a.push(stateChange{p: p}) }

// push sends a change to the phone. When the collection is broken the change
// waits for its recovery instead of getting lost.
func (a *App) push(c stateChange) {
	cli := a.client()
	if cli == nil || len(c.p.Mutations) == 0 {
		return
	}
	online := cli.IsConnected()
	if online {
		a.syncMu.Lock()
		err := cli.SendAppState(context.Background(), c.p)
		a.syncMu.Unlock()
		if err == nil {
			return
		}
		log.Printf("app state %s: %v", c.p.Type, err)
		if c.tries++; c.tries >= maxStateTries {
			a.ShowToast("Değişiklik telefona iletilemedi")
			return
		}
	}
	a.pendMu.Lock()
	a.pending[c.p.Type] = append(a.pending[c.p.Type], c)
	a.pendMu.Unlock()
	os.Remove(appStateMarker(c.p.Type)) // sync in full (now, or on the next connect), then retry
	if online {
		a.syncAppState()
	}
}
