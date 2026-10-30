-- 000021: multi-instance safety for twin background work.
-- The freshness worker claims due schedules with a lease so two app instances
-- do not probe the same plan; an expired lease is reclaimable after a crash.
-- Async generation runs record whether their creator was an admin (adoption
-- permission) and whether they were started by a browser or the worker.

ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS locked_by VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE twin_scene_schedules ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_twin_schedule_lease ON twin_scene_schedules(locked_until) WHERE enabled;

ALTER TABLE twin_generation_runs ADD COLUMN IF NOT EXISTS created_is_admin BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE twin_generation_runs ADD COLUMN IF NOT EXISTS origin VARCHAR(16) NOT NULL DEFAULT 'client';