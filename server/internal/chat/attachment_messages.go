package chat

import "encoding/json"

// cloudAttachmentIDs reads the attachment references used by the cloud
// renderer. Forwarded albums contain a separate envelope under inner.
func cloudAttachmentIDs(text string) []int64 {
	for range 8 {
		var envelope struct {
			Type         string `json:"type"`
			Inner        string `json:"inner"`
			AttachmentID int64  `json:"attachmentId"`
			Files        []struct {
				AttachmentID int64 `json:"attachmentId"`
			} `json:"files"`
		}
		if json.Unmarshal([]byte(text), &envelope) != nil {
			return nil
		}
		switch envelope.Type {
		case "forward":
			text = envelope.Inner
		case "file", "avatar-suggestion":
			return []int64{envelope.AttachmentID}
		case "album":
			ids := make([]int64, 0, len(envelope.Files))
			for _, file := range envelope.Files {
				ids = append(ids, file.AttachmentID)
			}
			return ids
		default:
			return nil
		}
	}
	return nil
}
