# The database image: the unmodified supabase/postgres image minus the GIS extensions.
#
# supabase/postgres ships PostGIS and pgRouting (GPL-2.0 or later) with the libraries they link
# (SFCGAL, GDAL, GEOS, PROJ). The Knowledge uses none of them (it needs pgvector, pgcrypto,
# pg_net, pg_stat_statements, supabase_vault and uuid-ossp), and a GPL component in a package
# that is handed to other parties comes with source obligations. So they are removed here and
# the result is flattened into one layer: deleting files in a later layer would leave them in
# the layer below, and the image would still carry them.
#
# Build: docker build -t knowledge-server-db:17.6.1.136 postgres   (docker compose does it)
FROM supabase/postgres:17.6.1.136 AS strip

RUN set -eu; \
    rm -rf /nix/store/*postgis* /nix/store/*pgrouting* /nix/store/*sfcgal* \
           /nix/store/*-gdal-[0-9]* /nix/store/*-geos-[0-9]* /nix/store/*-proj-[0-9]*; \
    # The symlink farms that assemble PostgreSQL and its plugins still point at the removed paths.
    for farm in /nix/store/*-postgresql-and-plugins-* /nix/store/*-user-environment; do \
      [ -d "$farm" ] && find "$farm" -type l | while read -r link; do [ -e "$link" ] || rm -f "$link"; done; \
    done; \
    find / -xdev \( -iname "*postgis*" -o -iname "*pgrouting*" -o -iname "address_standardizer*" -o -iname "*sfcgal*" \) -exec rm -rf {} + 2>/dev/null || true; \
    leftover=$(find / -xdev \( -iname '*postgis*' -o -iname '*pgrouting*' -o -iname 'address_standardizer*' -o -iname '*sfcgal*' \) -print | head -5); \
    if [ -n "$leftover" ]; then echo "GIS files still in the image:" >&2; echo "$leftover" >&2; exit 1; fi

# One layer, then the settings of the original image again (a COPY carries none of them).
FROM scratch
COPY --from=strip / /
ENV PATH=/nix/var/nix/profiles/default/bin:/usr/lib/postgresql/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    PGDATA=/var/lib/postgresql/data \
    POSTGRES_HOST=/var/run/postgresql \
    POSTGRES_USER=supabase_admin \
    POSTGRES_DB=postgres \
    POSTGRES_INITDB_ARGS="--allow-group-access --locale-provider=icu --encoding=UTF-8 --icu-locale=en_US.UTF-8" \
    LANG=en_US.UTF-8 \
    LANGUAGE=en_US:en \
    LC_ALL=en_US.UTF-8 \
    GRN_PLUGINS_DIR=/usr/lib/groonga/plugins \
    LOCALE_ARCHIVE=/nix/var/nix/profiles/default/lib/locale/locale-archive
EXPOSE 5432
STOPSIGNAL SIGINT
HEALTHCHECK --interval=2s --timeout=2s --retries=10 CMD pg_isready -U postgres -h localhost
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["postgres", "-D", "/etc/postgresql"]
