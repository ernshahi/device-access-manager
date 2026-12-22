-- An import changes many devices. Each has its own entry, which belongs to the
-- entry for the whole import.
ALTER TABLE changes ADD COLUMN part_of bigint REFERENCES changes;
