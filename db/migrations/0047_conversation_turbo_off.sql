-- Galactus fork: chat Turbo mode is off by default. Upstream's 0040 (0045
-- here) added conversations.turbo with DEFAULT true, which also switched it on
-- for every existing chat; no operator chose that, so it is turned off again.
-- An operator can still enable Turbo per conversation.
ALTER TABLE conversations ALTER COLUMN turbo SET DEFAULT false;
UPDATE conversations SET turbo = false WHERE turbo;
