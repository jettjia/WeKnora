// 问数回收建议队列:把规则建议落到独立表,保留处理状态与处理人,
// 供管理员后续回顾继续处理。该队列只保存运营判读,不改本体模型。
package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"gorm.io/gorm/clause"
)

// harvestSuggestionFingerprint 计算同一租户下建议的稳定指纹,防止每次收集重复建行。
func harvestSuggestionFingerprint(s QuestionLogSuggestion) string {
	domains := append([]string(nil), s.DomainIDs...)
	sort.Strings(domains)
	raw := s.Type + "\x00" + s.Question + "\x00" + s.SearchTerm + "\x00" + s.ObjectID + "\x00" + s.ErrorCode
	for _, domain := range domains {
		raw += "\x00" + domain
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// persistHarvestSuggestions upserts a batch of rule-derived suggestions. Existing
// handling state is preserved; only the observation fields are refreshed.
func (e *Engine) persistHarvestSuggestions(ctx context.Context, tenantID uint64, suggestions []QuestionLogSuggestion) error {
	if e == nil || e.repo == nil || e.repo.db == nil {
		return invalidInput("本体引擎不可用")
	}
	now := time.Now()
	for _, s := range suggestions {
		row := HarvestSuggestion{
			ID:          newID(),
			TenantID:    tenantID,
			Fingerprint: harvestSuggestionFingerprint(s),
			Type:        s.Type,
			Question:    s.Question,
			SearchTerm:  s.SearchTerm,
			ObjectID:    s.ObjectID,
			DomainIDs:   mustJSONList(s.DomainIDs),
			ErrorCode:   s.ErrorCode,
			Count:       s.Count,
			Status:      "pending",
			FirstSeenAt: now,
			LastSeenAt:  now,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := e.repo.db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "tenant_id"}, {Name: "fingerprint"}},
			DoUpdates: clause.Assignments(map[string]any{
				"count":        s.Count,
				"question":     s.Question,
				"search_term":  s.SearchTerm,
				"object_id":    s.ObjectID,
				"domain_ids":   mustJSONList(s.DomainIDs),
				"error_code":   s.ErrorCode,
				"last_seen_at": now,
				"updated_at":   now,
			}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// attachHarvestSuggestionState fills queue state back into the API payload.
func (e *Engine) attachHarvestSuggestionState(ctx context.Context, tenantID uint64, suggestions []QuestionLogSuggestion) error {
	if e == nil || e.repo == nil || e.repo.db == nil {
		return invalidInput("本体引擎不可用")
	}
	if len(suggestions) == 0 {
		return nil
	}
	fingerprints := make([]string, 0, len(suggestions))
	for _, s := range suggestions {
		fingerprints = append(fingerprints, harvestSuggestionFingerprint(s))
	}
	rows := make([]HarvestSuggestion, 0, len(fingerprints))
	if err := e.repo.db.WithContext(ctx).
		Where("tenant_id = ? AND fingerprint IN ?", tenantID, fingerprints).
		Find(&rows).Error; err != nil {
		return err
	}
	byFingerprint := make(map[string]HarvestSuggestion, len(rows))
	for _, row := range rows {
		byFingerprint[row.Fingerprint] = row
	}
	for i := range suggestions {
		if row, ok := byFingerprint[harvestSuggestionFingerprint(suggestions[i])]; ok {
			suggestions[i].ID = row.ID
			suggestions[i].Status = row.Status
			suggestions[i].Note = row.Note
			suggestions[i].HandledAt = row.HandledAt
			suggestions[i].HandledBy = row.HandledBy
		}
	}
	return nil
}

// UpdateHarvestSuggestion records an admin decision on one persisted suggestion.
func (e *Engine) UpdateHarvestSuggestion(ctx context.Context, tenantID uint64, userID, id, status, note string) error {
	if e == nil || e.repo == nil || e.repo.db == nil {
		return invalidInput("本体引擎不可用")
	}
	switch status {
	case "pending", "in_progress", "accepted", "dismissed":
	default:
		return invalidInput("invalid suggestion status")
	}
	now := time.Now()
	updates := map[string]any{
		"status":     status,
		"updated_at": now,
	}
	if note != "" {
		updates["note"] = note
	}
	if status == "pending" {
		updates["handled_at"] = nil
		updates["handled_by"] = ""
	} else {
		updates["handled_at"] = now
		updates["handled_by"] = userID
	}
	res := e.repo.db.WithContext(ctx).
		Model(&HarvestSuggestion{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func mustJSONList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	sorted := append([]string(nil), items...)
	sort.Strings(sorted)
	raw, err := json.Marshal(sorted)
	if err != nil {
		return "[]"
	}
	return string(raw)
}
