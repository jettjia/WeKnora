-- 000020 down: remove share links and schedule freshness fields.
DROP TABLE IF EXISTS twin_scene_shares;
DROP INDEX IF EXISTS idx_twin_schedule_due;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS run_count;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_change_at;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_duration_ms;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_alarms;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_entities;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_data_hash;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_error;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS last_status;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS created_by;