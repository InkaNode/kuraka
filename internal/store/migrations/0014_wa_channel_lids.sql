-- LIDs used as contact numbers in the Libredesk inbox.
CREATE TABLE wa_channel_lids (
    wa_channel_id INTEGER NOT NULL REFERENCES wa_channels(id) ON DELETE CASCADE,
    lid TEXT NOT NULL,
    PRIMARY KEY (wa_channel_id, lid)
);
