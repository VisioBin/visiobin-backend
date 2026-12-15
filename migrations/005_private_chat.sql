-- Migration: Update Chat for Private Messaging
ALTER TABLE chat_messages ADD COLUMN IF NOT EXISTS recipient_id UUID REFERENCES users(id) ON DELETE CASCADE;

-- Create index for faster retrieval of private conversations
CREATE INDEX IF NOT EXISTS idx_chat_private_conv ON chat_messages(sender_id, recipient_id);
