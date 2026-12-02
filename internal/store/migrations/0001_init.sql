-- Zygos schema v1. Raw measurements, profiles and settings only: derived
-- metrics are never stored.

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value BLOB
);

CREATE TABLE persons (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    slug         TEXT NOT NULL UNIQUE CHECK (slug GLOB '[a-z0-9]*' AND slug NOT GLOB '*[^a-z0-9-]*'),
    name         TEXT NOT NULL CHECK (name <> ''),
    sex          TEXT NOT NULL CHECK (sex IN ('M', 'F')),
    birth_date   TEXT NOT NULL,                 -- YYYY-MM-DD
    is_growing   INTEGER NOT NULL DEFAULT 0,    -- 1 = growing child (height extrapolation)
    tolerance_kg REAL NOT NULL DEFAULT 2.5 CHECK (tolerance_kg > 0),
    data_rev     INTEGER NOT NULL DEFAULT 0,    -- bumped by triggers/code on every change of this person's data
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE TABLE height_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    person_id   INTEGER NOT NULL REFERENCES persons(id) ON DELETE CASCADE,
    measured_at TEXT NOT NULL,                  -- YYYY-MM-DD
    height_cm   REAL NOT NULL CHECK (height_cm BETWEEN 30 AND 260),
    UNIQUE (person_id, measured_at)
);

CREATE TABLE devices (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    driver        TEXT NOT NULL,                -- 'okok', 'ble-wss', ...
    address       TEXT NOT NULL,                -- MAC (Linux/Windows) or CoreBluetooth UUID (macOS)
    model         TEXT,
    name          TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'ignored')),
    -- Calibration, applied at runtime only (measurements keep the raw weight):
    --   corrected = raw * weight_scale_factor + weight_offset_kg
    weight_offset_kg    REAL NOT NULL DEFAULT 0.0 CHECK (weight_offset_kg BETWEEN -20 AND 20),
    weight_scale_factor REAL NOT NULL DEFAULT 1.0 CHECK (weight_scale_factor BETWEEN 0.5 AND 1.5),
    first_seen_at TEXT NOT NULL,
    last_seen_at  TEXT NOT NULL,
    UNIQUE (driver, address)
);

CREATE TABLE measurements (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    measured_at        TEXT NOT NULL,           -- UTC, fixed-width RFC 3339 (sorts lexicographically)
    received_at        TEXT NOT NULL,
    source             TEXT NOT NULL CHECK (source IN ('ble', 'manual', 'import')),
    device_id          INTEGER REFERENCES devices(id) ON DELETE RESTRICT, -- NULL only for manual/import readings

    person_id          INTEGER REFERENCES persons(id) ON DELETE SET NULL,
    assignment_status  TEXT NOT NULL DEFAULT 'unassigned'
                       CHECK (assignment_status IN ('auto', 'manual', 'unassigned', 'ignored')),
    assigned_at        TEXT,

    weight_kg          REAL NOT NULL CHECK (weight_kg > 0),
    impedance_ohm      INTEGER,
    impedance_high_ohm INTEGER,
    heart_rate_bpm     INTEGER,
    extra_json         TEXT,

    driver             TEXT,
    protocol_version   TEXT,
    raw_payload        TEXT,

    note               TEXT,
    import_ref         TEXT UNIQUE,

    CHECK ((person_id IS NULL) = (assignment_status IN ('unassigned', 'ignored'))),
    CHECK (source <> 'ble' OR device_id IS NOT NULL)
);

CREATE INDEX idx_measurements_person_time ON measurements (person_id, measured_at);
CREATE INDEX idx_measurements_status      ON measurements (assignment_status);

-- persons.data_rev lets the exporter (and other processes) see which people changed.
CREATE TRIGGER measurements_ai AFTER INSERT ON measurements WHEN NEW.person_id IS NOT NULL
BEGIN
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = NEW.person_id;
END;

CREATE TRIGGER measurements_au AFTER UPDATE ON measurements
BEGIN
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = OLD.person_id;
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = NEW.person_id AND NEW.person_id IS NOT OLD.person_id;
END;

CREATE TRIGGER measurements_ad AFTER DELETE ON measurements WHEN OLD.person_id IS NOT NULL
BEGIN
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = OLD.person_id;
END;

CREATE TRIGGER height_logs_ai AFTER INSERT ON height_logs
BEGIN
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = NEW.person_id;
END;

CREATE TRIGGER height_logs_au AFTER UPDATE ON height_logs
BEGIN
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = OLD.person_id;
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = NEW.person_id AND NEW.person_id <> OLD.person_id;
END;

CREATE TRIGGER height_logs_ad AFTER DELETE ON height_logs
BEGIN
    UPDATE persons SET data_rev = data_rev + 1 WHERE id = OLD.person_id;
END;

-- Changing a device's calibration changes the corrected weight (and every
-- derived metric) of the people measured on it, so their exports are stale.
CREATE TRIGGER devices_calibration_au AFTER UPDATE OF weight_offset_kg, weight_scale_factor ON devices
BEGIN
    UPDATE persons SET data_rev = data_rev + 1
     WHERE id IN (SELECT DISTINCT person_id FROM measurements WHERE device_id = NEW.id AND person_id IS NOT NULL);
END;
