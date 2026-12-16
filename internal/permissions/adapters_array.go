package permissions

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type permissionArrayToken struct {
	start, end int
	value      string
}

func permissionArrayTokens(raw string) ([]permissionArrayToken, []int, error) {
	tokens := []permissionArrayToken{}
	commas := []int{}
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] == '#' {
			for i < len(raw)-1 && raw[i] != '\n' {
				i++
			}
			continue
		}
		if raw[i] == ',' {
			commas = append(commas, i)
			continue
		}
		if raw[i] != '"' && raw[i] != '\'' {
			continue
		}
		start, quote := i, raw[i]
		triple := i+2 < len(raw) && raw[i+1] == quote && raw[i+2] == quote
		if triple {
			i += 2
		}
		closed := false
		for i++; i < len(raw); i++ {
			if quote == '"' && raw[i] == '\\' {
				i++
				continue
			}
			if raw[i] != quote {
				continue
			}
			if triple {
				if i+2 >= len(raw) || raw[i+1] != quote || raw[i+2] != quote {
					continue
				}
				i += 2
			}
			closed = true
			break
		}
		if !closed {
			return nil, nil, fmt.Errorf("无法读取 TOML 工具列表")
		}
		var item struct {
			Value string `toml:"value"`
		}
		if toml.Unmarshal([]byte("value="+raw[start:i+1]), &item) != nil {
			return nil, nil, fmt.Errorf("TOML 工具列表不是字符串")
		}
		tokens = append(tokens, permissionArrayToken{start, i + 1, item.Value})
	}
	return tokens, commas, nil
}

// Keep existing quotes, whitespace, and every comment while editing only list members.
func preservePermissionArray(raw string, wanted []string) (string, error) {
	tokens, commas, err := permissionArrayTokens(raw)
	if err != nil {
		return "", err
	}
	counts := map[string]int{}
	for _, item := range wanted {
		counts[item]++
	}
	ranges := [][2]int{}
	for index, token := range tokens {
		if counts[token.value] > 0 {
			counts[token.value]--
			continue
		}
		ranges = append(ranges, [2]int{token.start, token.end})
		next := len(raw) - 1
		if index+1 < len(tokens) {
			next = tokens[index+1].start
		}
		comma := -1
		for _, pos := range commas {
			if pos >= token.end && pos < next {
				comma = pos
				break
			}
		}
		if comma < 0 {
			prev := 0
			if index > 0 {
				prev = tokens[index-1].end
			}
			for _, pos := range commas {
				if pos >= prev && pos < token.start {
					comma = pos
				}
			}
		}
		if comma >= 0 {
			ranges = append(ranges, [2]int{comma, comma + 1})
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i][0] < ranges[j][0] })
	merged := [][2]int{}
	for _, span := range ranges {
		if len(merged) > 0 && span[0] <= merged[len(merged)-1][1] {
			if span[1] > merged[len(merged)-1][1] {
				merged[len(merged)-1][1] = span[1]
			}
		} else {
			merged = append(merged, span)
		}
	}
	for i := len(merged) - 1; i >= 0; i-- {
		span := merged[i]
		raw = raw[:span[0]] + raw[span[1]:]
	}
	additions := []string{}
	for _, item := range wanted {
		if counts[item] > 0 {
			additions = append(additions, item)
			counts[item]--
		}
	}
	if len(additions) == 0 {
		return raw, nil
	}
	tokens, commas, err = permissionArrayTokens(raw)
	if err != nil {
		return "", err
	}
	if len(tokens) > 0 {
		last := tokens[len(tokens)-1]
		trailing := false
		for _, pos := range commas {
			if pos >= last.end {
				trailing = true
			}
		}
		if !trailing {
			raw = raw[:last.end] + "," + raw[last.end:]
		}
	}
	close := len(raw) - 1
	if strings.Contains(raw, "\n") {
		newline := "\n"
		if strings.Contains(raw, "\r\n") {
			newline = "\r\n"
		}
		lineStart := strings.LastIndex(raw[:close], "\n") + 1
		if strings.TrimSpace(raw[lineStart:close]) == "" {
			close = lineStart
		}
		text := ""
		if close > 0 && raw[close-1] != '\n' {
			text = newline
		}
		for _, item := range additions {
			encoded, _ := json.Marshal(item)
			text += "  " + string(encoded) + "," + newline
		}
		raw = raw[:close] + text + raw[close:]
	} else {
		text := ""
		for i, item := range additions {
			if i > 0 {
				text += ", "
			}
			encoded, _ := json.Marshal(item)
			text += string(encoded)
		}
		if close > 0 && raw[close-1] != '[' && raw[close-1] != ' ' && raw[close-1] != '\t' {
			text = " " + text
		}
		raw = raw[:close] + text + raw[close:]
	}
	return raw, nil
}
