package scada

import "encoding/json"

const PublishWarningMGPSourceReview = "MGP_SOURCE_REVIEW"

// mgpSourceReviewWarning reads only new import provenance. The marker is inert
// editor metadata and is stripped from runtime responses with other compat
// fields. Confirmation acknowledges limitations; it does not enable scripts or
// certify a candidate binding or an original-vendor match.
func mgpSourceReviewWarning(raw []byte) *PublishWarning {
	var envelope struct {
		Compat map[string]json.RawMessage `json:"compat"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return nil
	}
	marker, found := envelope.Compat["mgpImport"]
	if !found {
		return nil
	}
	var review struct {
		RequiresReview *bool `json:"requiresReview"`
	}
	if err := json.Unmarshal(marker, &review); err == nil && review.RequiresReview != nil && !*review.RequiresReview {
		return nil
	}
	return &PublishWarning{Code: PublishWarningMGPSourceReview, Message: "该画面包含待复核的 MGP 转换来源；请检查导入诊断、静态外观、未支持图元/交互及人工绑定。确认发布不代表源动态或原厂效果已经还原"}
}
