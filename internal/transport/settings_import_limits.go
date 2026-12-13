package transport

import (
	"errors"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/importer"
)

// importLimits are the operator-tunable ingest bounds. Hard safety ceilings stay
// in the importer package; these settings can only lower them.
type importLimits struct {
	MaxArchiveMB int `json:"maxArchiveMB"`
	MaxJSONMB    int `json:"maxJsonMB"`
	MaxEntries   int `json:"maxEntries"`
}

func validateImportLimits(v importLimits) error {
	if v.MaxArchiveMB < 1 || v.MaxArchiveMB > 50 {
		return errors.New("导入归档上限必须为 1 至 50 MB")
	}
	if v.MaxJSONMB < 1 || v.MaxJSONMB > 16 {
		return errors.New("单 JSON 上限必须为 1 至 16 MB")
	}
	if v.MaxEntries < 100 || v.MaxEntries > 10000 {
		return errors.New("归档条目上限必须为 100 至 10000")
	}
	return nil
}

// applyImportLimits updates the importer bounds for subsequent requests. The
// running history store is unaffected; this only controls new imports.
func applyImportLimits(v *importLimits) {
	if v == nil {
		importer.SetLimits(importer.DefaultLimits())
		return
	}
	importer.SetLimits(importer.Limits{
		MaxArchiveBytes: int64(v.MaxArchiveMB) << 20,
		MaxJSONBytes:    int64(v.MaxJSONMB) << 20,
		MaxEntries:      v.MaxEntries,
	})
}

// importLimitsResponse is the API shape; nil means compiled defaults.
func importLimitsResponse(v *importLimits) gin.H {
	if v == nil {
		return nil
	}
	return gin.H{"maxArchiveMB": v.MaxArchiveMB, "maxJsonMB": v.MaxJSONMB, "maxEntries": v.MaxEntries}
}
