package render

// FontCapability 描述某个字体族/样式在当前平台实际解析到的字体文件。
// 供系统诊断页展示“引擎/字体/是否内嵌/回退”能力，不参与渲染决策。
type FontCapability struct {
	Family           string `json:"family"`
	Style            string `json:"style"`
	Requested        string `json:"requested"`
	Path             string `json:"path"`
	Digest           string `json:"digest"`
	Embedded         bool   `json:"embedded"`
	Fallback         bool   `json:"fallback"`
	FallbackPath     string `json:"fallbackPath,omitempty"`
	FallbackEmbedded bool   `json:"fallbackEmbedded"`
	Exact            bool   `json:"exact"`
	Error            string `json:"error,omitempty"`
}

// FontCapabilities 返回代表字体族（常规/粗体）的实际字体来源，用于能力诊断。
func FontCapabilities() []FontCapability {
	families := []struct {
		family string
		label  string
	}{
		{"arial", "Arial"}, {"verdana", "Verdana"}, {"tahoma", "Tahoma"},
		{"simsun", "SimSun"}, {"microsoftyahei", "Microsoft YaHei"}, {"黑体", "SimHei"},
	}
	styles := []struct {
		index int
		label string
	}{{0, "regular"}, {1, "bold"}}
	out := make([]FontCapability, 0, len(families)*len(styles))
	for _, family := range families {
		for _, style := range styles {
			item := FontCapability{Family: family.label, Style: style.label, Requested: family.family}
			choice, err := chooseFont(family.family, style.index)
			if err != nil || choice == nil || choice.primary == nil {
				if err != nil {
					item.Error = err.Error()
				} else {
					item.Error = "未找到可用字体"
				}
				out = append(out, item)
				continue
			}
			item.Path = choice.primaryPath
			item.Embedded = choice.primaryEmbedded
			item.Digest = choice.primary.digestHex()
			item.Exact = choice.exact
			item.Fallback = choice.primaryPath != choice.fallbackPath && choice.fallbackPath != ""
			if choice.fallback != nil {
				item.FallbackPath = choice.fallbackPath
				item.FallbackEmbedded = choice.fallbackEmbedded
			}
			out = append(out, item)
		}
	}
	return out
}

// EmbeddedFontStatus 报告随包字体是否可用及其摘要/许可证。
type EmbeddedFontStatus struct {
	Available bool   `json:"available"`
	Path      string `json:"path"`
	Digest    string `json:"digest"`
	License   string `json:"license"`
	Vendor    string `json:"vendor"`
}

func EmbeddedFontStatusInfo() EmbeddedFontStatus {
	out := EmbeddedFontStatus{Available: embeddedFontAvailable(), Path: embeddedFontPath, License: embeddedFontLicense, Vendor: embeddedFontVendor}
	if out.Available {
		if font, err := loadEmbeddedFont(); err == nil && font != nil {
			out.Digest = font.digestHex()
		}
	}
	return out
}
