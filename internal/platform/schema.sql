PRAGMA application_id=1347376946;
PRAGMA user_version=1;
CREATE TABLE meta (name TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE users (
 id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, role TEXT NOT NULL,
 site TEXT NOT NULL, grants TEXT NOT NULL, salt BLOB NOT NULL, password BLOB NOT NULL,
 otp BLOB NOT NULL, last_step INTEGER NOT NULL, active INTEGER NOT NULL DEFAULT 1,
 created INTEGER NOT NULL, last_login INTEGER NOT NULL
);
CREATE TABLE invites (
 digest TEXT PRIMARY KEY, id TEXT NOT NULL UNIQUE, name TEXT NOT NULL UNIQUE COLLATE NOCASE, role TEXT NOT NULL,
 site TEXT NOT NULL, grants TEXT NOT NULL, expires INTEGER NOT NULL
);
CREATE TABLE sessions (
 digest TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires INTEGER NOT NULL, seen INTEGER NOT NULL
);
CREATE INDEX sessions_ttl ON sessions(expires);
CREATE TABLE sites (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, origins TEXT NOT NULL, actions TEXT NOT NULL,
 active INTEGER NOT NULL, secret_hash TEXT NOT NULL, key_rev INTEGER NOT NULL,
 version INTEGER NOT NULL, policy TEXT NOT NULL, created INTEGER NOT NULL, updated INTEGER NOT NULL
);
CREATE TABLE policies (
 site TEXT NOT NULL REFERENCES sites(id), version INTEGER NOT NULL, policy TEXT NOT NULL,
 actor TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY(site,version)
);
CREATE TABLE buckets (
 id TEXT PRIMARY KEY, spent REAL NOT NULL, last INTEGER NOT NULL, expires INTEGER NOT NULL
);
CREATE INDEX bucket_ttl ON buckets(expires);
CREATE TABLE bans (
 id TEXT PRIMARY KEY, site TEXT NOT NULL REFERENCES sites(id), kind TEXT NOT NULL,
 subject TEXT NOT NULL, until_at INTEGER NOT NULL, note TEXT NOT NULL, created INTEGER NOT NULL,
 UNIQUE(site,kind,subject)
);
CREATE TABLE flows (
 id TEXT PRIMARY KEY, site TEXT NOT NULL REFERENCES sites(id), action TEXT NOT NULL,
 origin TEXT NOT NULL, operation TEXT NOT NULL, version INTEGER NOT NULL, key_rev INTEGER NOT NULL,
 risk TEXT NOT NULL, reason TEXT NOT NULL, tags TEXT NOT NULL, created INTEGER NOT NULL, expires INTEGER NOT NULL,
 solved INTEGER, solve_ms INTEGER, device TEXT, ticket TEXT UNIQUE, deadline INTEGER, verified INTEGER,
 verify_ms INTEGER, completed INTEGER, verdict TEXT NOT NULL DEFAULT '',
 UNIQUE(site,operation)
);
CREATE INDEX flow_ttl ON flows(created);
CREATE INDEX flow_filter ON flows(site,action,created);
CREATE INDEX risk_window ON flows(site,action,json_extract(tags,'$[#-1]'),created);
CREATE TABLE feedback (
 site TEXT NOT NULL, event TEXT NOT NULL, operation TEXT NOT NULL, kind TEXT NOT NULL, at INTEGER NOT NULL,
 PRIMARY KEY(site,event), UNIQUE(site,operation,kind)
);
CREATE INDEX feedback_ttl ON feedback(at);
CREATE TABLE events (
 id INTEGER PRIMARY KEY, at INTEGER NOT NULL, site TEXT NOT NULL, action TEXT NOT NULL,
 version INTEGER NOT NULL, flow TEXT NOT NULL, stage TEXT NOT NULL, reason TEXT NOT NULL,
 risk TEXT NOT NULL, ms INTEGER NOT NULL, device TEXT NOT NULL
);
CREATE INDEX event_filter ON events(site,at);
CREATE INDEX event_ttl ON events(at);
CREATE TABLE metrics (
 hour INTEGER NOT NULL, site TEXT NOT NULL, action TEXT NOT NULL, version INTEGER NOT NULL,
 stage TEXT NOT NULL, reason TEXT NOT NULL, total INTEGER NOT NULL,
 PRIMARY KEY(hour,site,action,version,stage,reason)
);
CREATE TABLE audit (
 id INTEGER PRIMARY KEY, at INTEGER NOT NULL, actor TEXT NOT NULL, site TEXT NOT NULL,
 action TEXT NOT NULL, detail TEXT NOT NULL
);
CREATE INDEX audit_site ON audit(site,at);
