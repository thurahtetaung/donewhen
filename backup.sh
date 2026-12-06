#!/bin/sh
set -eu
cd /home/ubuntu/donewhen
mkdir -p backups
f="backups/donewhen-$(date -u +%Y%m%dT%H%M%SZ).sql.gz"
docker compose exec -T db pg_dump -U donewhen donewhen </dev/null | gzip > "$f.tmp"
mv "$f.tmp" "$f"
ls -1t backups/donewhen-*.sql.gz | tail -n +8 | xargs -r rm -f
