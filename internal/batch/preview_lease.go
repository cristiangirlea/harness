package batch

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Only the process holding the original handles can retire this preview.
type previewLease struct {
	root, work, nonce    string
	dir                  *os.Root
	children             map[string]*os.Root
	file                 *os.File
	original, tree, repo os.FileInfo
}

func newPreviewLease(parent string) (*previewLease, error) {
	root, err := os.MkdirTemp(parent, "hrn-preview-")
	if err != nil {
		return nil, err
	}
	p := &previewLease{root: root, work: filepath.Join(root, "tree"), nonce: rand.Text(), children: make(map[string]*os.Root)}
	if p.dir, err = os.OpenRoot(root); err != nil {
		return p, err
	}
	if err = p.init(); err != nil {
		p.close()
		return p, err
	}
	return p, nil
}

func (p *previewLease) init() error {
	var err error
	if p.original, err = p.dir.Stat("."); err != nil {
		return err
	}
	if p.file, err = p.dir.OpenFile("lease", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600); err != nil {
		return err
	}
	if _, err = p.file.WriteString(p.nonce); err != nil {
		return err
	}
	for name, identity := range map[string]*os.FileInfo{"tree": &p.tree, "repo": &p.repo} {
		if err = p.dir.Mkdir(name, 0700); err != nil {
			return err
		}
		child, err := p.dir.OpenRoot(name)
		if err != nil {
			return err
		}
		p.children[name] = child
		if *identity, err = child.Stat("."); err != nil {
			return err
		}
	}
	return nil
}

func (p *previewLease) close() {
	for name, child := range p.children {
		child.Close()
		delete(p.children, name)
	}
	if p.file != nil {
		p.file.Close()
		p.file = nil
	}
	if p.dir != nil {
		p.dir.Close()
		p.dir = nil
	}
}

func samePreviewDir(path string, original os.FileInfo) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && os.SameFile(info, original)
}

func (p *previewLease) owned() bool {
	if p.file == nil || p.dir == nil || p.work != filepath.Join(p.root, "tree") || !samePreviewDir(p.root, p.original) {
		return false
	}
	held, err := p.file.Stat()
	if err != nil {
		return false
	}
	named, err := p.dir.Lstat("lease")
	if err != nil || !named.Mode().IsRegular() || !os.SameFile(held, named) || named.Size() != int64(len(p.nonce)) {
		return false
	}
	buf := make([]byte, len(p.nonce))
	_, err = p.file.ReadAt(buf, 0)
	return err == nil && string(buf) == p.nonce
}

func (p *previewLease) valid() bool {
	return p.owned() && samePreviewDir(p.work, p.tree) && samePreviewDir(filepath.Join(p.root, "repo"), p.repo)
}

func (p *previewLease) remove() error {
	if !p.valid() {
		return errors.New("preview lease changed")
	}
	// Remove through the held directory, never a path supplied by a check or a saved receipt.
	for _, name := range []string{"tree", "repo"} {
		original := p.tree
		if name == "repo" {
			original = p.repo
		}
		if !p.owned() || !samePreviewDir(filepath.Join(p.root, name), original) {
			return fmt.Errorf("preview %s changed", name)
		}
		child := p.children[name]
		entries, err := fs.ReadDir(child.FS(), ".")
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !p.owned() || !samePreviewDir(filepath.Join(p.root, name), original) {
				return fmt.Errorf("preview %s changed", name)
			}
			if err := child.RemoveAll(entry.Name()); err != nil {
				return err
			}
		}
		child.Close()
		delete(p.children, name)
		if !p.owned() || !samePreviewDir(filepath.Join(p.root, name), original) {
			return fmt.Errorf("preview %s changed", name)
		}
		if err := p.dir.Remove(name); err != nil {
			return err
		}
	}
	if !p.owned() {
		return errors.New("preview ownership lost")
	}
	if err := p.file.Close(); err != nil {
		return err
	}
	p.file = nil
	if err := p.dir.Remove("lease"); err != nil {
		return err
	}
	p.close()
	if !samePreviewDir(p.root, p.original) {
		return errors.New("preview root changed")
	}
	return os.Remove(p.root)
}
