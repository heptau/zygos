package importer

// Schema returns the JSON Schema (draft 2020-12) of the import format. It is
// printed by `zygos import --schema`, served by the MCP server and published
// on the website; a test keeps it in line with the Go types.
func Schema() string { return schemaJSON }

const schemaJSON = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "https://zygos.80.cz/schema/import-v1.json",
  "title": "Zygos import",
  "description": "Persons, heights and weighings to add to Zygos. Import only adds: existing persons are left unchanged, duplicates are skipped, nothing is ever overwritten or deleted. Weights are raw kg (imports are not calibrated). A measurement with a person is stored as assigned; one without goes to the queue of unassigned measurements.",
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "format": { "const": "zygos-import" },
    "version": { "const": 1 },
    "persons": {
      "type": "array",
      "description": "Persons to create. A slug that exists already is skipped.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["slug", "name", "sex", "birth_date"],
        "properties": {
          "slug": { "type": "string", "pattern": "^[a-z0-9][a-z0-9-]*$", "description": "Short identifier used by heights and measurements, also the export file name." },
          "name": { "type": "string", "minLength": 1 },
          "sex": { "enum": ["M", "F"] },
          "birth_date": { "type": "string", "format": "date", "description": "YYYY-MM-DD" },
          "tolerance_kg": { "type": "number", "exclusiveMinimum": 0, "default": 2.5, "description": "How far a weight may differ from the person's usual one to be assigned to them automatically." }
        }
      }
    },
    "heights": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["person", "date", "height_cm"],
        "properties": {
          "person": { "type": "string", "description": "Slug of an existing or imported person." },
          "date": { "type": "string", "format": "date", "description": "YYYY-MM-DD" },
          "height_cm": { "type": "number", "minimum": 30, "maximum": 260 }
        }
      }
    },
    "measurements": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["measured_at", "weight_kg"],
        "properties": {
          "person": { "type": "string", "description": "Slug of an existing or imported person; leave out to put the measurement into the queue." },
          "measured_at": { "type": "string", "description": "RFC 3339, e.g. 2026-05-01T07:30:00+02:00. Without a zone it is read as local time of the computer running Zygos." },
          "weight_kg": { "type": "number", "exclusiveMinimum": 0, "maximum": 700 },
          "impedance_ohm": { "type": ["integer", "null"], "minimum": 1, "maximum": 3000 },
          "impedance_high_ohm": { "type": ["integer", "null"], "minimum": 1, "maximum": 3000 },
          "heart_rate_bpm": { "type": ["integer", "null"], "minimum": 20, "maximum": 250 },
          "note": { "type": "string" },
          "tags": { "type": "array", "uniqueItems": true, "description": "Context of the weighing, from a fixed list. In CSV: one cell, separated by |.",
            "items": { "enum": ["after_workout", "after_meal", "evening", "clothed", "with_object", "illness", "holiday"] } },
          "ref": { "type": "string", "description": "Your own unique id of this weighing. Importing the same ref again adds nothing." }
        }
      }
    }
  },
  "anyOf": [
    { "required": ["persons"] },
    { "required": ["heights"] },
    { "required": ["measurements"] }
  ]
}
`
