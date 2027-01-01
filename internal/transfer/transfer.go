// Package transfer moves the settings to another computer: all cluster configs
// with their own add-on values, the SSH key and the access to the clusters, in
// one file with a password. proxkube Desktop reads and writes the same file.
package transfer

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

const (
	magic      = "PKDX1"
	iterations = 300_000
	maxSize    = 64 << 20
)

// ErrPassword means that the password is wrong, or the file was changed.
var ErrPassword = errors.New("wrong password, or the file is damaged")

func cipherFor(password string, salt []byte) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// The file is: magic, salt (16), nonce (12), tag (16), encrypted zip.
func encrypt(plain []byte, password string) ([]byte, error) {
	head := make([]byte, 28)
	if _, err := rand.Read(head); err != nil {
		return nil, err
	}
	c, err := cipherFor(password, head[:16])
	if err != nil {
		return nil, err
	}
	sealed := c.Seal(nil, head[16:], plain, []byte(magic))
	cut := len(sealed) - c.Overhead()
	return bytes.Join([][]byte{[]byte(magic), head, sealed[cut:], sealed[:cut]}, nil), nil
}

func decrypt(data []byte, password string) ([]byte, error) {
	data, ok := bytes.CutPrefix(data, []byte(magic))
	if !ok || len(data) < 44 {
		return nil, errors.New("this is not a file from proxkube (*.pkbackup)")
	}
	c, err := cipherFor(password, data[:16])
	if err != nil {
		return nil, err
	}
	plain, err := c.Open(nil, data[16:28], append(append([]byte{}, data[44:]...), data[28:44]...), []byte(magic))
	if err != nil {
		return nil, ErrPassword
	}
	return plain, nil
}

// Export writes the configs in dir into the file to. active is the config in use.
func Export(dir, active, to, password string) (clusters int, err error) {
	if len([]rune(password)) < 8 {
		return 0, errors.New("the password needs at least 8 characters")
	}
	if _, err := os.Stat(to); err == nil {
		return 0, fmt.Errorf("%s already exists", to)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.env"))
	if err != nil {
		return 0, err
	}
	if active != "" && filepath.Dir(active) != filepath.Clean(dir) {
		files = append(files, active)
	}
	if len(files) == 0 {
		return 0, fmt.Errorf("no configuration in %s", dir)
	}
	var buf bytes.Buffer
	p := pack{z: zip.NewWriter(&buf)}
	settings := map[string]string{"ActiveConfig": filepath.Base(active)}
	key := ""
	for _, f := range files {
		env := p.cluster(f)
		if f == active || settings["Host"] == "" {
			settings["Host"], settings["User"] = env["PROXMOX_HOST"], env["PROXMOX_USER"]
			key = core.ExpandHome(env["PROXMOX_SSH_KEY"])
		}
	}
	p.file("ssh/id_proxkube", key)
	p.file("ssh/id_proxkube.pub", key+".pub")
	j, jerr := json.Marshal(settings)
	p.add("settings.json", j)
	if err = errors.Join(p.err, jerr, p.z.Close()); err != nil {
		return 0, err
	}
	sealed, err := encrypt(buf.Bytes(), password)
	if err != nil {
		return 0, err
	}
	return len(files), os.WriteFile(to, sealed, 0o600)
}

// pack collects files and remembers the first thing that went wrong.
type pack struct {
	z   *zip.Writer
	err error
}

func (p *pack) add(name string, b []byte) {
	w, err := p.z.Create(name)
	if err == nil {
		_, err = w.Write(b)
	}
	p.err = errors.Join(p.err, err)
}

// file adds a file if there is one.
func (p *pack) file(name, from string) {
	if b, err := os.ReadFile(from); err == nil {
		p.add(name, b)
	}
}

// cluster adds a config and what belongs to it.
func (p *pack) cluster(f string) map[string]string {
	text, err1 := core.ReadConfigFile(f)
	env, err2 := core.ParseEnvFile(f)
	p.err = errors.Join(p.err, err1, err2)
	p.add("clusters/"+filepath.Base(f), text)
	name := strings.TrimSuffix(filepath.Base(f), ".env")
	values, _ := filepath.Glob(filepath.Join(filepath.Dir(f), name+".addon-values", "*.yaml"))
	for _, v := range values {
		p.file("clusters/"+name+".addon-values/"+filepath.Base(v), v)
	}
	p.file("kube/"+name, core.ExpandHome(env["KUBECONFIG_LOCAL"]))
	return env
}

// Result says what an import brought.
type Result struct {
	Configs []string // paths
	Values  int
	Key     string
	Kube    []string
	Active  string // config to use
}

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Import takes the settings over into dir. What is there already is kept as an
// earlier version. def is the path proxkube looks at by itself: the active
// config goes there if there is none yet.
func Import(from, password, dir, def string) (Result, error) {
	var r Result
	files, err := unpack(from, password)
	if err != nil {
		return r, err
	}
	var settings struct{ ActiveConfig string }
	if err := json.Unmarshal(files["settings.json"], &settings); err != nil {
		return r, errors.New("the file is incomplete: settings.json is missing")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return r, err
	}
	if b := files["ssh/id_proxkube"]; b != nil {
		r.Key = filepath.Join(dir, "id_proxkube")
		if err := errors.Join(put(r.Key, b), put(r.Key+".pub", files["ssh/id_proxkube.pub"])); err != nil {
			return r, err
		}
	}
	_, derr := os.Stat(def)
	for name, b := range files {
		base, ok := strings.CutPrefix(name, "clusters/")
		if !ok || !strings.HasSuffix(base, ".env") || !safe.MatchString(base) {
			continue
		}
		to := filepath.Join(dir, base)
		if base == settings.ActiveConfig {
			if os.IsNotExist(derr) {
				to = def
			}
			r.Active = to
		}
		if err := r.config(to, strings.TrimSuffix(base, ".env"), b, files); err != nil {
			return r, err
		}
	}
	if len(r.Configs) == 0 {
		return r, errors.New("there is no cluster in this file")
	}
	if r.Active == "" {
		r.Active = r.Configs[0]
	}
	return r, nil
}

func unpack(from, password string) (map[string][]byte, error) {
	data, err := os.ReadFile(from)
	if err != nil {
		return nil, err
	}
	plain, err := decrypt(data, password)
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(bytes.NewReader(plain), int64(len(plain)))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, f := range z.File {
		if files[f.Name], err = read(f); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// config writes one cluster with all that belongs to it.
func (r *Result) config(to, name string, text []byte, files map[string][]byte) error {
	if err := core.WriteConfigFile(to, text); err != nil {
		return err
	}
	r.Configs = append(r.Configs, to)
	env, err := core.ParseEnvFile(to)
	if err != nil {
		return err
	}
	// the key lies somewhere else on this computer
	if _, err := os.Stat(core.ExpandHome(env["PROXMOX_SSH_KEY"])); r.Key != "" && err != nil {
		if err := core.SetConfigValues(to, map[string]string{"PROXMOX_SSH_KEY": r.Key, "TEMPLATE_SSH_KEY_FILE": r.Key + ".pub"}); err != nil {
			return err
		}
	}
	if kube := files["kube/"+name]; kube != nil && env["KUBECONFIG_LOCAL"] != "" {
		p := core.ExpandHome(env["KUBECONFIG_LOCAL"])
		if _, err := os.Stat(p); os.IsNotExist(err) { // never replace an access that is there
			if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, kube, 0o600)); err != nil {
				return err
			}
			r.Kube = append(r.Kube, p)
		}
	}
	dir := strings.TrimSuffix(to, ".env") + ".addon-values"
	for f, b := range files {
		folder, file := path.Split(f)
		if folder != "clusters/"+name+".addon-values/" || !strings.HasSuffix(file, ".yaml") || !safe.MatchString(file) {
			continue
		}
		if err := errors.Join(os.MkdirAll(dir, 0o700), put(filepath.Join(dir, file), b)); err != nil {
			return err
		}
		r.Values++
	}
	return nil
}

// put writes a file; another one with this name is kept as *.before-import.
func put(p string, b []byte) error {
	if b == nil {
		return nil
	}
	if old, err := os.ReadFile(p); err == nil && !bytes.Equal(old, b) {
		if err := os.WriteFile(p+".before-import", old, 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(p, b, 0o600)
}

func read(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxSize+1))
	if err == nil && len(b) > maxSize {
		err = fmt.Errorf("%s is too large", f.Name)
	}
	return b, err
}
