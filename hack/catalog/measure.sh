# Writes one measurement every 10 seconds. PostgREST is told once that there
# is a new table.
export PGHOST=$POSTGRES_HOST PGPORT=$POSTGRES_PORT PGDATABASE=$POSTGRES_DB PGUSER=$POSTGRES_USER PGPASSWORD=$POSTGRES_PASSWORD
trap 'exit 0' TERM
ready=
while true; do
  if [ -z "$ready" ]; then
    psql -qc "create table if not exists measurements (at timestamptz default now(), value numeric)" -c "notify pgrst, 'reload schema'" && ready=yes
  fi
  psql -qAtc "insert into measurements (value) values (round((20 + 5 * random())::numeric, 1)) returning 'stored ' || value" || ready=
  sleep 10 & wait $!
done
