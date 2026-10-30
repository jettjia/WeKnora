-- 000021: multi-instance safety for twin background work (sqlite).
ALTER TABLE twin_scene_schedules ADD COLUMN locked_by VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE twin_scene_schedules ADD COLUMN locked_until DATETIME;
CREATE INDEX IF NOT EXISTS idx_twin_schedule_lease ON twin_scene_schedules(locked_until);

ALTER TABLE twin_generation_runs ADD COLUMN created_is_admin INTEGER NOT NULL DEFAULT 0;
ALTER TABLE twin_generation_runs ADD COLUMN origin VARCHAR(16) NOT NULL DEFAULT 'client';