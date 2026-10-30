-- 000020 down (sqlite): remove share links and schedule freshness fields.
DROP TABLE IF EXISTS twin_scene_shares;
DROP INDEX IF EXISTS idx_twin_schedule_due;
ALTER TABLE twin_scene_schedules DROP COLUMN run_count;
ALTER TABLE twin_scene_schedules DROP COLUMN last_change_at;
ALTER TABLE twin_scene_schedules DROP COLUMN last_duration_ms;
ALTER TABLE twin_scene_schedules DROP COLUMN last_alarms;
ALTER TABLE twin_scene_schedules DROP COLUMN last_entities;
ALTER TABLE twin_scene_schedules DROP COLUMN last_data_hash;
ALTER TABLE twin_scene_schedules DROP COLUMN last_error;
ALTER TABLE twin_scene_schedules DROP COLUMN last_status;
ALTER TABLE twin_scene_schedules DROP COLUMN created_by;