#!/usr/bin/env bash
# Starts the PostgreSQL server that is part of the Ubuntu image of GitHub, and writes its address as DATABASE_URL=...
# usage: start-postgres.sh >> "${GITHUB_ENV}"
set -euo pipefail

# The server lives as long as the job, and only the machine itself can reach it.
# The password is no word, because the comparison looks for it in every message.
PASSWORD="$(openssl rand -hex 16)"
readonly PASSWORD
# GitHub shows the variables of a step in its log, but not this text.
echo "::add-mask::${PASSWORD}" >&2

sudo systemctl start postgresql.service
sudo -u postgres psql --quiet --no-psqlrc --command "ALTER USER postgres PASSWORD '${PASSWORD}'" >&2
echo "DATABASE_URL=postgres://postgres:${PASSWORD}@127.0.0.1:5432/postgres?sslmode=disable"
