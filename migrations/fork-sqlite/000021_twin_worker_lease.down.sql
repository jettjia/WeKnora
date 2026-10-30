-- 000021 down (sqlite): remove worker lease and run-origin fields.
DROP INDEX IF EXISTS idx_twin_schedule_lease;
ALTER TABLE twin_scene_schedules DROP COLUMN locked_until;
ALTER TABLE twin_scene_schedules DROP COLUMN locked_by;
ALTER TABLE twin_generation_runs DROP COLUMN origin;
ALTER TABLE twin_generation_runs DROP COLUMN created_is_admin;