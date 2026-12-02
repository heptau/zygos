-- Per-scale configuration as a JSON object of strings: values the user enters (the bindkey and MAC of an encrypted
-- Xiaomi scale) and values a driver keeps between connections (the user slot it registered on a Beurer scale).
ALTER TABLE devices ADD COLUMN config TEXT NOT NULL DEFAULT '{}';
