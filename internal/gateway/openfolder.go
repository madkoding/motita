package gateway

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/gitx"
)

// OpenedFolder is the answer of POST /v1/sessions/open-folder: the conversation that works in the
// folder, and whether it was already there with something in it.
type OpenedFolder struct {
	Session SessionStatus `json:"session"`
	Resumed bool          `json:"resumed"`
}

// openFolderPath is the endpoint a terminal opens the folder it was launched in with.
const openFolderPath = "/v1/sessions/open-folder"

// handleOpenFolder answers with the conversation that works in a folder of this machine: the one
// already there, or a new one.
//
// It is how `motita` works where it was launched. The folder is the user's own and usually outside
// the gateway's workspace, which a page may only choose with the whole disk allowed. Here the
// choice was made by somebody at a shell of this machine, standing in that folder, so the route
// takes the bearer token alone: the page's cookie does not open it, and it is never forwarded to
// or from another computer (see proxyRefused). The commands stay confined to the folder as in any
// session.
func (s *Server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		// Fresh asks for a new conversation there even when the folder has one: it is /new.
		Fresh bool `json:"fresh"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	dir, problem := WorkFolder(s.opts.WorkspaceDir, body.Path)
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	// One at a time: two terminals opened together in a folder share its conversation.
	s.openFolderMu.Lock()
	defer s.openFolderMu.Unlock()
	if !body.Fresh {
		if c := s.sessionInFolder(dir); c != nil {
			c.touch()
			writeJSON(w, http.StatusOK, OpenedFolder{Session: c.status(), Resumed: !c.dormant()})
			return
		}
	}
	s.makeRoom()
	conv, err := s.createSession()
	if err != nil {
		refuseSession(w, err)
		return
	}
	conv.setUnlisted(!body.Fresh)
	if p := s.projectAt(dir); p != nil {
		s.placeInProject(conv, p.ID, p, false)
	} else {
		placeInFolder(conv, dir)
	}
	s.offerThreads(conv)
	if body.Fresh {
		s.saveSession(conv)
	}
	writeJSON(w, http.StatusCreated, OpenedFolder{Session: conv.status()})
}

// refuseSession answers why a conversation could not be created: 409 for a full gateway, where
// closing one is the way out, and 501 for one that cannot build conversations at all.
func refuseSession(w http.ResponseWriter, err error) {
	status := http.StatusNotImplemented
	if errors.Is(err, ErrCeilingReached) {
		status = http.StatusConflict
	}
	writeError(w, status, err.Error())
}

// WorkFolder is the real path of a folder a conversation may work in, or why it may not.
//
// The refusals are a project's (see folderProblem), plus motita's own folder. They are the places
// where confining the commands to the folder would confine nothing: a home folder or a disk's root
// holds the keys the sandbox hides from every other session.
//
// The path is taken as a place below the top of its disk, with no ".." left in it, before the disk is
// asked anything: what is looked at is what the refusals are then decided on.
func WorkFolder(workspaceRoot, raw string) (dir, problem string) {
	raw = strings.TrimSpace(raw)
	if !filepath.IsAbs(raw) {
		return "", "the folder must be an absolute path"
	}
	root := volumeRoot(raw)
	if rel, err := filepath.Rel(root, raw); err == nil && filepath.IsLocal(rel) {
		dir = realPath(filepath.Join(root, rel))
	}
	if dir == "" || !isDir(dir) {
		return "", errNoFolder
	}
	if problem = folderProblem(workspaceRoot, dir); problem != "" {
		return "", problem
	}
	own := config.Dir()
	inWorkspace := workspaceRoot != "" && pathWithinOrSame(realPath(workspaceRoot), dir)
	if own != "" && !inWorkspace && pathWithinOrSame(realPath(own), dir) {
		return "", "that is motita's own folder, where its keys and conversations are"
	}
	return dir, ""
}

// realPath is path with its links resolved, or as written when they cannot be.
func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// sessionInFolder is the conversation last used among the ones that work in dir, nil when there is
// none. A merged one is read-only and does not count.
func (s *Server) sessionInFolder(dir string) *conversation {
	var found *conversation
	var used time.Time
	for _, c := range s.snapshot() {
		c.stateMu.Lock()
		here := c.id != DefaultSession && !c.closing && !c.merged && c.workspace != "" && gitx.SamePath(c.workspace, dir)
		last := c.lastUsed
		c.stateMu.Unlock()
		if here && (found == nil || last.After(used)) {
			found, used = c, last
		}
	}
	return found
}

// projectAt is the project whose folder is dir, nil when there is none.
func (s *Server) projectAt(dir string) *Project {
	for _, p := range s.allProjects() {
		if p.Dir != "" && gitx.SamePath(p.Dir, dir) {
			return &p
		}
	}
	return nil
}

// placeInFolder makes a conversation of no project work in a folder of the user's, with the
// instruction files the folder carries. The folder is not the gateway's: deleting the conversation
// leaves it alone (see releaseFreeSessionDir).
func placeInFolder(conv *conversation, dir string) {
	conv.setProjectID("", dir, "")
	conv.svc.SetWorkspace(dir)
	applyRuntimeTo(conv.svc, nil, dir)
}

// makeRoom closes, at the ceiling, the longest unused of the conversations a terminal opened and
// nobody spoke in. They are not listed, so the user could not close one to make room.
func (s *Server) makeRoom() {
	if s.sessionCount() < s.maxSessions() {
		return
	}
	var oldest *conversation
	var used time.Time
	for _, c := range s.snapshot() {
		if !c.isUnlisted() || !c.dormant() {
			continue
		}
		c.stateMu.Lock()
		last := c.lastUsed
		c.stateMu.Unlock()
		if oldest == nil || last.Before(used) {
			oldest, used = c, last
		}
	}
	if oldest != nil && oldest.closeIfBlank() {
		oldest.closeForGood()
		s.forget(oldest.id)
		s.deletePersistedSession(oldest.id)
	}
}

func (c *conversation) setUnlisted(on bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.unlisted = on
}

func (c *conversation) isUnlisted() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.unlisted
}

// ErrNoOpenFolder is a gateway from before a terminal could open a folder in it.
var ErrNoOpenFolder = errors.New("the running gateway is older than this motita and cannot open folders: " +
	"restart it with `motita gateway stop` and `motita gateway start`")

// OpenFolder asks for the conversation that works in a folder of the gateway's machine. fresh asks
// for a new one even when the folder has one already. This client does not move to it.
func (c *Client) OpenFolder(ctx context.Context, path string, fresh bool) (OpenedFolder, error) {
	var out OpenedFolder
	err := c.postJSON(ctx, openFolderPath, map[string]any{"path": path, "fresh": fresh}, &out)
	if statusIs(err, http.StatusNotFound, http.StatusMethodNotAllowed) {
		err = ErrNoOpenFolder
	}
	return out, err
}
