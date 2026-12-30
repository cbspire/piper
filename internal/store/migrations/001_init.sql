CREATE TABLE projects (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	reference  TEXT NOT NULL,
	target     TEXT NOT NULL,
	options    TEXT NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE comparisons (
	id          TEXT PRIMARY KEY,
	grp         TEXT NOT NULL,
	project     TEXT NOT NULL DEFAULT '',
	reference   TEXT NOT NULL,
	target      TEXT NOT NULL,
	viewport    TEXT NOT NULL,
	status      TEXT NOT NULL,
	stage       TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	finished_at INTEGER,
	summary     TEXT,
	size        INTEGER NOT NULL DEFAULT 0,
	-- Who runs it, to tell the comparisons a crash left behind.
	owner_pid   INTEGER NOT NULL,
	owner       TEXT NOT NULL
);

CREATE INDEX comparisons_created ON comparisons (created_at DESC);
CREATE INDEX comparisons_project ON comparisons (project, created_at DESC);
