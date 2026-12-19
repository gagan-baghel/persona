CREATE TABLE assistant_behavior_events (
    cursor bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor text NOT NULL CHECK (actor IN ('owner','default','agent','system')),
    entity text NOT NULL CHECK (entity IN ('page','entry','ask')),
    target text NOT NULL CHECK (target ~ '^[0-9a-f]{64}$'),
    version bigint NOT NULL CHECK (version > 0),
    event text NOT NULL CHECK (event IN ('exposure','tap','answer','record','wrong','undo','superseded')),
    exposure bigint REFERENCES assistant_behavior_events(cursor),
    ask_round text NOT NULL CHECK (ask_round = '' OR ask_round ~ '^[0-9a-f]{64}$')
);
CREATE UNIQUE INDEX assistant_behavior_answers ON assistant_behavior_events(ask_round)
    WHERE event = 'answer';
