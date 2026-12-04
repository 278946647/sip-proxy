package network

import "strings"

// ListNetworkUCI 执行 `uci show network`，解析出所有 interface / device 段。
// 仅用于只读展示；写操作走各 Apply* 并带防回滚守护。
func ListNetworkUCI() map[string]any {
	out, err := uci("show", "network")
	if err != nil {
		return map[string]any{"interfaces": []any{}, "devices": []any{}, "error": err.Error()}
	}

	type section struct {
		name    string
		typ     string
		options map[string][]string
	}
	sections := map[string]*section{}
	var order []string

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "network.") {
			continue
		}
		rest := strings.TrimPrefix(line, "network.")
		// 段声明：network.X=TYPE（X 中不含 '.'）
		if eq := strings.IndexByte(rest, '='); eq >= 0 {
			before := rest[:eq]
			if !strings.Contains(before, ".") {
				name := before
				typ := rest[eq+1:]
				if _, ok := sections[name]; !ok {
					sections[name] = &section{name: name, typ: typ, options: map[string][]string{}}
					order = append(order, name)
				}
				continue
			}
		}
		// 选项：network.name.key='value'
		dot := strings.IndexByte(rest, '.')
		if dot < 0 {
			continue
		}
		name := rest[:dot]
		kv := rest[dot+1:]
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			continue
		}
		key := kv[:eq]
		val := strings.Trim(kv[eq+1:], "'")
		sec, ok := sections[name]
		if !ok {
			sec = &section{name: name, options: map[string][]string{}}
			sections[name] = sec
			order = append(order, name)
		}
		sec.options[key] = append(sec.options[key], val)
	}

	interfaces := []map[string]any{}
	devices := []map[string]any{}
	for _, n := range order {
		s := sections[n]
		m := map[string]any{"name": n, "type": s.typ}
		for k, v := range s.options {
			if len(v) == 1 {
				m[k] = v[0]
			} else {
				m[k] = v
			}
		}
		switch s.typ {
		case "interface":
			interfaces = append(interfaces, m)
		case "device":
			devices = append(devices, m)
		}
	}
	return map[string]any{"interfaces": interfaces, "devices": devices}
}
