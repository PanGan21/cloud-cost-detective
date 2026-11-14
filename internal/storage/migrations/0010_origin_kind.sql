-- Milestone 8: the origin kind of the daily rollup (section 5.4.2). Only a fetch of a quick start makes totals, and
-- quick starts start with milestone 8. Thus each existing row is line_items, and the rollup needs no rebuild.
ALTER TABLE daily_cost ADD COLUMN origin_kind VARCHAR DEFAULT 'line_items';
ALTER TABLE daily_cost ALTER COLUMN origin_kind SET NOT NULL;
