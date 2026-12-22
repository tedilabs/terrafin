package tui

import "strings"

// Only abbreviate for display. Commands, selection and searches always
// use the full address. A quote inside a string key is escaped by Terraform.
func splitKey(addr string) (string, string) {
	if strings.HasSuffix(addr, `"]`) {
		if i := strings.LastIndex(addr, `["`); i >= 0 {
			return addr[:i], addr[i+2 : len(addr)-2]
		}
	}
	return addr, ""
}

// Common key segments are often longer than the distinguishing part of
// a for_each key. Find them during the existing pass over filtered rows.
type instanceKeys struct {
	prefix, suffix string
	seen           bool
}

func (k *instanceKeys) add(addr string) {
	_, key := splitKey(addr)
	if key == "" {
		return
	}
	if !k.seen {
		k.prefix, k.suffix, k.seen = key, key, true
		return
	}
	i := 0
	for i < min(len(key), len(k.prefix)) && k.prefix[i] == key[i] {
		i++
	}
	k.prefix = k.prefix[:i]
	i = 0
	for i < min(len(key), len(k.suffix)) && k.suffix[len(k.suffix)-1-i] == key[len(key)-1-i] {
		i++
	}
	k.suffix = k.suffix[len(k.suffix)-i:]
}

func (k instanceKeys) label(addr string, n int) string {
	if width(addr) <= n {
		return addr
	}
	base, key := splitKey(addr)
	if key == "" || n < 12 {
		return tail(addr, n)
	}
	// Preserve the original name when dropping just the module path fits.
	name := base[strings.LastIndexByte(base, '.')+1:]
	if width(name)+width(key)+5 <= n {
		return tail(addr, n)
	}
	// Cut the shared parts only at delimiters, never inside a UTF-8 sequence.
	left := strings.LastIndexAny(k.prefix, "-_/.:") + 1
	right := 0
	if i := strings.IndexAny(k.suffix, "-_/.:"); i >= 0 {
		right = len(k.suffix) - i
	}
	room := n - 5
	nameW := min(width(name), room/3)
	if width(key) > room-nameW && left+right < len(key) {
		if left > 0 {
			key = "…" + key[left:]
		}
		if right > 0 {
			stem := key[:len(key)-right]
			key = stem + tail(key[len(stem):], max(1, room-nameW-width(stem)))
		}
	}
	if width(key) <= room-3 {
		nameW = min(width(name), room-width(key))
	}
	return "…" + clip(name, nameW) + `["` + middle(key, room-nameW) + `"]`
}
