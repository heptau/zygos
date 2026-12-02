-- Context of a weighing: a few fixed tags (see tags.go), comma separated in the order of the list.
ALTER TABLE measurements ADD COLUMN tags TEXT NOT NULL DEFAULT '';
