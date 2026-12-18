-- The original SOS endpoint used the account ID, but earlier Sequelize
-- schemas could attach a volunteer profile foreign key to the same column.
DO $$
DECLARE
  volunteer_column SMALLINT;
  reference_name TEXT;
BEGIN
  SELECT attnum INTO volunteer_column
    FROM pg_attribute
    WHERE attrelid = 'sos_alerts'::regclass AND attname = 'volunteer_id' AND NOT attisdropped;

  FOR reference_name IN
    SELECT conname FROM pg_constraint
    WHERE conrelid = 'sos_alerts'::regclass AND contype = 'f'
      AND confrelid = 'volunteers'::regclass AND conkey = ARRAY[volunteer_column]
  LOOP
    EXECUTE format('ALTER TABLE sos_alerts DROP CONSTRAINT %I', reference_name);
  END LOOP;

  UPDATE sos_alerts s SET volunteer_id = v.user_id
  FROM volunteers v
  WHERE s.volunteer_id = v.id
    AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = s.volunteer_id);

  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'sos_alerts'::regclass AND contype = 'f'
      AND confrelid = 'users'::regclass AND conkey = ARRAY[volunteer_column]
  ) THEN
    ALTER TABLE sos_alerts ADD CONSTRAINT sos_alerts_volunteer_user_fk
      FOREIGN KEY (volunteer_id) REFERENCES users(id) ON UPDATE CASCADE ON DELETE CASCADE NOT VALID;

    -- Keep historical orphan records readable while enforcing the reference on new writes.
    IF NOT EXISTS (
      SELECT 1 FROM sos_alerts s WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.id = s.volunteer_id)
    ) THEN
      ALTER TABLE sos_alerts VALIDATE CONSTRAINT sos_alerts_volunteer_user_fk;
    END IF;
  END IF;
END;
$$;

CREATE INDEX IF NOT EXISTS sos_alerts_active_volunteer_idx ON sos_alerts (volunteer_id, created_at DESC)
  WHERE status = 'active';
