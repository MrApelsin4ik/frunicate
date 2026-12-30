-- Keep a bounded list of changed message IDs so the in-memory search index
-- can catch up after a write. No message contents are stored here.
CREATE TABLE IF NOT EXISTS message_search_changes (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id INTEGER NOT NULL
);

CREATE TRIGGER IF NOT EXISTS message_search_insert AFTER INSERT ON messages BEGIN
    INSERT INTO message_search_changes (message_id) VALUES (NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS message_search_update
AFTER UPDATE OF ciphertext, nonce, deleted_at, chat_id, topic_id ON messages BEGIN
    INSERT INTO message_search_changes (message_id) VALUES (NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS message_search_delete AFTER DELETE ON messages BEGIN
    INSERT INTO message_search_changes (message_id) VALUES (OLD.id);
END;
CREATE TRIGGER IF NOT EXISTS message_search_limit_added AFTER INSERT ON message_view_once BEGIN
    INSERT INTO message_search_changes (message_id) VALUES (NEW.message_id);
END;
CREATE TRIGGER IF NOT EXISTS message_search_limit_removed AFTER DELETE ON message_view_once BEGIN
    INSERT INTO message_search_changes (message_id) VALUES (OLD.message_id);
END;
CREATE TRIGGER IF NOT EXISTS message_search_prune AFTER INSERT ON message_search_changes
WHEN NEW.seq % 256 = 0 BEGIN
    DELETE FROM message_search_changes WHERE seq <= NEW.seq - 8192;
END;
