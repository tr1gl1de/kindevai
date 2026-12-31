-- orchestrator: a chat message that is a command ("/help", "/clear"...) names it here. The platform answers a command
-- itself, so such a message never waits for a run of the CLI; '' for an ordinary message, as every earlier one is.
ALTER TABLE orchestrator_messages ADD COLUMN command TEXT NOT NULL DEFAULT '';
