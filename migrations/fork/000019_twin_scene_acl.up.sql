-- 000019: scene visibility + ACL display name.
-- Visibility is a scene-level narrowing: data access still requires a domain
-- grant. scene_acl only narrows who may open the scene object; it never widens
-- the data boundary.

ALTER TABLE twin_scenes ADD COLUMN IF NOT EXISTS visibility VARCHAR(16) NOT NULL DEFAULT 'domain_grant';
ALTER TABLE twin_scene_permissions ADD COLUMN IF NOT EXISTS subject_name VARCHAR(128) NOT NULL DEFAULT '';