# Fills a database with examples, then runs the SQL from the MIGRATION variable
# in one transaction: it works as a whole, or nothing has happened.
export PGHOST=$POSTGRES_HOST PGPORT=$POSTGRES_PORT PGUSER=$POSTGRES_USER PGPASSWORD=$POSTGRES_PASSWORD PGDATABASE=$POSTGRES_DB
until pg_isready -q; do sleep 1; done
psql -q -v ON_ERROR_STOP=1 <<'SQL'
CREATE TABLE IF NOT EXISTS customers (id serial PRIMARY KEY, name text NOT NULL, email text);
INSERT INTO customers (name, email) SELECT 'Customer ' || n, 'c' || n || '@example.com' FROM generate_series(1, 10000) n
  WHERE NOT EXISTS (SELECT FROM customers);
CREATE TABLE IF NOT EXISTS migrations (sql text PRIMARY KEY, result text, seconds numeric, at timestamptz DEFAULT now());
SQL
start=$(date +%s)
if out=$(printf '%s\n' "$MIGRATION" | psql -v ON_ERROR_STOP=1 --single-transaction 2>&1); then result=worked; else result="failed: $out"; fi
echo "$out"; echo "the migration $result"
psql -q -v sql="$MIGRATION" -v result="$result" -v took=$(( $(date +%s) - start )) <<'SQL'
INSERT INTO migrations (sql, result, seconds) VALUES (:'sql', :'result', :'took') ON CONFLICT DO NOTHING;
NOTIFY pgrst, 'reload schema';
SQL
trap 'exit 0' TERM
while :; do sleep 3600 & wait $!; done
