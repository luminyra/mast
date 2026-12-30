-- Events could be stored with an anonymous ID of any length, and one that is too
-- long for an entry of a B-tree could not be noted here. The digest keeps a row
-- unique, and the hash index, which holds no value, finds the rows of an ID.
ALTER TABLE erasure_visitors DROP CONSTRAINT erasure_visitors_pkey;
CREATE UNIQUE INDEX erasure_visitors_id_idx ON erasure_visitors (app_id, md5(anonymous_id), until);
CREATE INDEX erasure_visitors_lookup_idx ON erasure_visitors USING hash (anonymous_id);
