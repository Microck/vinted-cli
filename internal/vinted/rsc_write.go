package vinted

import (
	"strconv"
	"strings"
)

// writeHead follows a reference without resolving its children. Unlike the
// read-only parser, it distinguishes missing references from explicit nulls.
func (p *rscPage) writeHead(value any, depth int) (any, bool) {
	if depth > 24 {
		return nil, false
	}
	s, ok := value.(string)
	if !ok || !strings.HasPrefix(s, "$") {
		return value, true
	}
	if strings.HasPrefix(s, "$$") {
		return rscText(s[1:]), true
	}
	match := rscRefRe.FindStringSubmatch(s)
	if match == nil {
		return nil, false
	}
	target, ok := p.row(match[1])
	if !ok {
		return nil, false
	}
	for _, key := range strings.Split(strings.TrimPrefix(match[2], ":"), ":") {
		if key == "" {
			continue
		}
		target, ok = p.writeHead(target, depth+1)
		if !ok {
			return nil, false
		}
		switch parent := target.(type) {
		case map[string]any:
			target, ok = parent[key]
		case []any:
			var index int
			index, err := strconv.Atoi(key)
			ok = err == nil && index >= 0 && index < len(parent)
			if ok {
				target = parent[index]
			}
		default:
			ok = false
		}
		if !ok {
			return nil, false
		}
	}
	return p.writeHead(target, depth+1)
}

// writeValue recursively resolves a value intended for a write. Any missing,
// unsupported or cyclic reference stops the operation instead of becoming null.
func (p *rscPage) writeValue(value any, depth int) (any, bool) {
	if depth > 24 {
		return nil, false
	}
	value, ok := p.writeHead(value, depth)
	if !ok {
		return nil, false
	}
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, field := range v {
			field, ok := p.writeValue(field, depth+1)
			if !ok {
				return nil, false
			}
			out[key] = field
		}
		return out, true
	case []any:
		out := make([]any, len(v))
		for i, field := range v {
			field, ok := p.writeValue(field, depth+1)
			if !ok {
				return nil, false
			}
			out[i] = field
		}
		return out, true
	default:
		return value, true
	}
}

// writePhotos resolves only fields submitted to the upload API. Display-only
// photo metadata is not needed to preserve the gallery.
func (p *rscPage) writePhotos(value any, orientations bool) (any, bool) {
	value, ok := p.writeHead(value, 0)
	if !ok {
		return nil, false
	}
	list, ok := value.([]any)
	if !ok {
		return nil, false
	}
	keys := []string{"id"}
	if orientations {
		keys = append(keys, "orientation")
	}
	out := make([]any, len(list))
	for i, raw := range list {
		value, ok := p.writeHead(raw, 0)
		if !ok {
			return nil, false
		}
		photo, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		fields := make(map[string]any, len(keys))
		for _, key := range keys {
			value, exists := photo[key]
			if !exists {
				return nil, false
			}
			value, ok := p.writeValue(value, 0)
			if !ok {
				return nil, false
			}
			fields[key] = value
		}
		out[i] = fields
	}
	return out, true
}
