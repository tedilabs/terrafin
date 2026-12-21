package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
	"golang.org/x/sys/unix"
)

// StateSource identifies a revision after an access check. Read is called
// only on a cache miss and must reject a change during the download.
type StateSource struct {
	Key, Version string
	Empty        bool
	Read         func(context.Context) (Inventory, error)
}

type Inventory struct {
	Managed       int
	Serial        int64
	Lineage, Hash string
	Resources     []Address
}

type Address struct {
	Address, Type string
	// Only live state previews use these fields. Keep them out of the disk index.
	mode, status string
}

var (
	errStateFormat  = errors.New("unrecognized state format")
	errStateChanged = errors.New("state changed during inspection")
	errStateAccess  = errors.New("cannot read state")
)

// Use only the v4 index fields. Never decode or retain attribute values,
// outputs or provider data in an inventory.
func ParseInventory(data []byte) (Inventory, error) {
	var raw struct {
		Version   int
		Serial    *int64
		Lineage   string
		Resources []struct {
			Mode, Module, Type, Name string
			Instances                []struct {
				Deposed, Status string
				Key             json.RawMessage `json:"index_key"`
			}
		}
	}
	if json.Unmarshal(data, &raw) != nil || raw.Version != 4 || raw.Serial == nil || *raw.Serial < 0 || raw.Lineage == "" || raw.Resources == nil {
		return Inventory{}, errStateFormat
	}
	idx := Inventory{Serial: *raw.Serial, Lineage: raw.Lineage, Hash: fmt.Sprintf("%x", sha256.Sum256(data))}
	for _, r := range raw.Resources {
		if r.Type == "" || r.Name == "" || r.Mode != "managed" && r.Mode != "data" || r.Instances == nil {
			return Inventory{}, errStateFormat
		}
		base := r.Type + "." + r.Name
		if r.Mode == "data" {
			base = "data." + base
		}
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for _, instance := range r.Instances {
			if instance.Deposed != "" {
				continue
			}
			addr := base
			if k := instance.Key; len(k) > 0 && string(k) != "null" {
				var index int
				var name string
				switch {
				case json.Unmarshal(k, &index) == nil && index >= 0:
					addr += "[" + strconv.Itoa(index) + "]"
				case json.Unmarshal(k, &name) == nil:
					addr += "[" + string(hclwrite.TokensForValue(cty.StringVal(name)).Bytes()) + "]"
				default:
					return Inventory{}, errStateFormat
				}
			}
			idx.Resources = append(idx.Resources, Address{Address: addr, Type: r.Type, mode: r.Mode, status: instance.Status})
			if r.Mode == "managed" {
				idx.Managed++
			}
		}
	}
	return idx, nil
}

const maxStateBytes = 64 << 20

func readInventory(ctx context.Context, r io.Reader) (Inventory, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxStateBytes+1))
	if err != nil {
		return Inventory{}, errStateAccess
	}
	if len(b) > maxStateBytes {
		return Inventory{}, errors.New("state exceeds the 64 MiB inventory limit")
	}
	if err = ctx.Err(); err != nil {
		return Inventory{}, err
	}
	return ParseInventory(b)
}

func (r *Discovery) StateSource(ctx context.Context, t Target) (StateSource, error) {
	if err := ctx.Err(); err != nil {
		return StateSource{}, err
	}
	if t.Problem != "" {
		return StateSource{}, errStateAccess
	}
	if t.Backend == "s3" {
		return r.s3Source(ctx, t)
	}
	if t.Hosted() {
		if err := r.setup(ctx, t.Root); err != nil {
			return StateSource{}, errStateAccess
		}
		return r.hostedSource(ctx, t)
	}
	if t.Backend != "local" {
		return StateSource{}, errStateAccess
	}
	v, err := localVersion(t.Location)
	if errors.Is(err, os.ErrNotExist) {
		return StateSource{Key: t.Key, Empty: true}, nil
	}
	if err != nil {
		return StateSource{}, errStateAccess
	}
	return StateSource{Key: t.Key, Version: v, Read: func(ctx context.Context) (Inventory, error) {
		if err := ctx.Err(); err != nil {
			return Inventory{}, err
		}
		f, err := openLocalState(t.Location, v)
		if err != nil {
			return Inventory{}, err
		}
		defer func() { _ = f.Close() }()
		idx, err := readInventory(ctx, f)
		if current, e := localVersion(t.Location); e != nil || current != v {
			return Inventory{}, errStateChanged
		}
		return idx, err
	}}, nil
}

func openLocalState(path, version string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, errStateAccess
	}
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || fileVersion(st) != version {
		_ = f.Close()
		return nil, errStateChanged
	}
	return f, nil
}

// Terraform can create a zero-byte file when locking a new workspace.
// Both that file and an absent state hash as the empty byte sequence.
func localStateHash(path string) (string, error) {
	version, err := localVersion(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Sprintf("%x", sha256.Sum256(nil)), nil
	}
	if err != nil {
		return "", errStateAccess
	}
	f, err := openLocalState(path, version)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", errStateAccess
	}
	if current, err := localVersion(path); err != nil || current != version {
		return "", errStateChanged
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func localVersion(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || unix.Access(path, unix.R_OK) != nil {
		return "", errStateAccess
	}
	return fileVersion(st), nil
}

func fileVersion(st unix.Stat_t) string {
	return fmt.Sprintf("%d/%d/%d/%d/%d", st.Dev, st.Ino, st.Size, st.Mtim.Nano(), st.Ctim.Nano())
}
