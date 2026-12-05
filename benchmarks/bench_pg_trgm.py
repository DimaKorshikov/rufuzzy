"""Reproducible benchmark comparing rufuzzy against real PostgreSQL pg_trgm (GIN & GiST).

Runs an ephemeral local PostgreSQL container (`postgres:17-alpine`, `--rm`), loads the exact
200,000-row Yandex Geo Reviews (MIT) catalog and the same 100 deterministic queries from
benchmarks/compare_models.py, records SQL statements, index build time, on-disk index size,
EXPLAIN (ANALYZE, BUFFERS) plans, p50/p99 latency, QPS, and Top-5 hit rate, and merges the
`pg_trgm` block into benchmarks/results.json + benchmarks/RESULTS.md.

Zero external Python dependencies (uses `docker` CLI + `psql` inside the container).
"""
from __future__ import annotations

import hashlib
import json
import math
import re
import statistics
import subprocess
import sys
import tempfile
import time
from datetime import date
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BENCH_DIR = ROOT / "benchmarks"
sys.path.insert(0, str(BENCH_DIR))

from compare_models import build_scale_queries, load_geo_catalog, percentile, render_results_md


def run_psql(cid: str, sql: str) -> str:
    proc = subprocess.run(
        ["docker", "exec", "-i", cid, "psql", "-U", "postgres", "-d", "bench", "-v", "ON_ERROR_STOP=1", "-At"],
        input=sql,
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"psql failed:\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}")
    return proc.stdout


def esc_sql(s: str) -> str:
    return "'" + s.replace("'", "''") + "'"


def main() -> int:
    catalog = load_geo_catalog(200_000)
    if len(catalog) < 200_000:
        raise RuntimeError("Need 200k catalog; run benchmarks/fetch_open_datasets.py --geo-reviews")
    q_rows = build_scale_queries(catalog, 100)

    container_name = f"rufuzzy-pgtrgm-bench-{int(time.time())}"
    cid = subprocess.check_output(
        [
            "docker",
            "run",
            "-d",
            "--rm",
            "--name",
            container_name,
            "-e",
            "POSTGRES_PASSWORD=bench",
            "-e",
            "POSTGRES_DB=bench",
            "postgres:17-alpine",
            "-c",
            "shared_buffers=256MB",
            "-c",
            "work_mem=32MB",
            "-c",
            "maintenance_work_mem=256MB",
        ],
        text=True,
    ).strip()

    try:
        # Wait until PostgreSQL accepts queries
        for _ in range(40):
            chk = subprocess.run(
                ["docker", "exec", cid, "pg_isready", "-U", "postgres", "-d", "bench"],
                capture_output=True,
                text=True,
                check=False,
            )
            if chk.returncode == 0:
                break
            time.sleep(0.5)
        else:
            raise RuntimeError("PostgreSQL container failed to become ready")

        pg_ver = run_psql(cid, "SHOW server_version;").strip()
        image_digest = ""
        try:
            dig = subprocess.check_output(
                ["docker", "image", "inspect", "--format", "{{index .RepoDigests 0}}", "postgres:17-alpine"],
                text=True,
                stderr=subprocess.DEVNULL,
            ).strip()
            image_digest = dig
        except Exception:
            try:
                image_digest = subprocess.check_output(
                    ["docker", "image", "inspect", "--format", "{{.Id}}", "postgres:17-alpine"],
                    text=True,
                    stderr=subprocess.DEVNULL,
                ).strip()
            except Exception:
                image_digest = ""
        catalog_path = BENCH_DIR / "data" / "yandex_geo_orgs_200k.txt"
        catalog_sha = hashlib.sha256(catalog_path.read_bytes()).hexdigest() if catalog_path.exists() else ""
        run_psql(
            cid,
            "CREATE EXTENSION pg_trgm;\n"
            "CREATE TABLE orgs (id int PRIMARY KEY, name text NOT NULL, name_low text NOT NULL);\n",
        )

        # Bulk COPY 200k rows cleanly via CSV
        with tempfile.NamedTemporaryFile("w", encoding="utf-8", suffix=".tsv", delete=False) as tf:
            tmp_tsv = Path(tf.name)
            for idx, name in enumerate(catalog):
                clean = name.replace("\\", "\\\\").replace("\t", " ").replace("\r", " ").replace("\n", " ")
                tf.write(f"{idx}\t{clean}\t{clean.lower()}\n")
        try:
            with tmp_tsv.open("rb") as fh:
                proc = subprocess.run(
                    [
                        "docker",
                        "exec",
                        "-i",
                        cid,
                        "psql",
                        "-U",
                        "postgres",
                        "-d",
                        "bench",
                        "-v",
                        "ON_ERROR_STOP=1",
                        "-c",
                        "COPY orgs (id, name, name_low) FROM STDIN;",
                    ],
                    stdin=fh,
                    capture_output=True,
                    check=False,
                )
                if proc.returncode != 0:
                    raise RuntimeError(f"COPY failed: {proc.stderr.decode(errors='ignore')}")
        finally:
            tmp_tsv.unlink(missing_ok=True)

        run_psql(cid, "ANALYZE orgs;")

        modes: list[dict] = []

        # Mode 1: GiST KNN index (`ORDER BY name_low <-> $1 LIMIT 5`)
        t0 = time.perf_counter()
        run_psql(cid, "CREATE INDEX idx_orgs_gist ON orgs USING gist (name_low gist_trgm_ops); ANALYZE orgs;")
        gist_build_ms = round((time.perf_counter() - t0) * 1000.0, 1)
        gist_mb = round(int(run_psql(cid, "SELECT pg_relation_size('idx_orgs_gist');").strip()) / 1e6, 2)

        gist_sql = "SELECT id, name_low FROM orgs ORDER BY name_low <-> $1 LIMIT 5"
        gist_explain = run_psql(
            cid,
            f"EXPLAIN (ANALYZE, BUFFERS) SELECT id, name_low FROM orgs ORDER BY name_low <-> {esc_sql(q_rows[0][2].lower())} LIMIT 5;",
        ).strip()

        # Measure 100 queries via a single persistent psql session timing server-side execution
        gist_stats = measure_pg_mode(cid, q_rows, mode="gist")
        modes.append(
            {
                "key": "pg_trgm_gist",
                "name": "PostgreSQL 17 pg_trgm (GiST KNN)",
                "index_type": "GiST (gist_trgm_ops)",
                "sql": gist_sql,
                "build_ms": gist_build_ms,
                "index_mb": gist_mb,
                "explain_sample": gist_explain.splitlines()[:8],
                **gist_stats,
            }
        )

        # Drop GiST and build GIN index (`WHERE name_low % $1 ORDER BY similarity DESC LIMIT 5`)
        run_psql(cid, "DROP INDEX idx_orgs_gist;")
        t0 = time.perf_counter()
        run_psql(cid, "CREATE INDEX idx_orgs_gin ON orgs USING gin (name_low gin_trgm_ops); ANALYZE orgs;")
        gin_build_ms = round((time.perf_counter() - t0) * 1000.0, 1)
        gin_mb = round(int(run_psql(cid, "SELECT pg_relation_size('idx_orgs_gin');").strip()) / 1e6, 2)

        gin_sql = "SELECT id, name_low FROM orgs WHERE name_low % $1 ORDER BY similarity(name_low, $1) DESC LIMIT 5"
        gin_explain = run_psql(
            cid,
            f"EXPLAIN (ANALYZE, BUFFERS) SELECT id, name_low FROM orgs WHERE name_low % {esc_sql(q_rows[0][2].lower())} "
            f"ORDER BY similarity(name_low, {esc_sql(q_rows[0][2].lower())}) DESC LIMIT 5;",
        ).strip()

        gin_stats = measure_pg_mode(cid, q_rows, mode="gin")
        modes.append(
            {
                "key": "pg_trgm_gin",
                "name": "PostgreSQL 17 pg_trgm (GIN %)",
                "index_type": "GIN (gin_trgm_ops, default similarity_threshold=0.3)",
                "sql": gin_sql,
                "build_ms": gin_build_ms,
                "index_mb": gin_mb,
                "explain_sample": gin_explain.splitlines()[:8],
                **gin_stats,
            }
        )

        m_ver = re.search(r'Version\s*=\s*"([^"]+)"', (ROOT / "version.go").read_text(encoding="utf-8"))
        ru_ver = m_ver.group(1) if m_ver else ""
        pg_block = {
            "date": date.today().isoformat(),
            "rufuzzy_version": ru_ver,
            "pg_version": f"PostgreSQL {pg_ver}",
            "image": "postgres:17-alpine",
            "image_digest": image_digest,
            "catalog_sha256": catalog_sha,
            "catalog_size": len(catalog),
            "n_queries": len(q_rows),
            "modes": modes,
        }

        res_json = BENCH_DIR / "results.json"
        if res_json.exists():
            payload = json.loads(res_json.read_text(encoding="utf-8"))
            payload["pg_trgm"] = pg_block
            res_json.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
            (BENCH_DIR / "RESULTS.md").write_text(render_results_md(payload), encoding="utf-8")
        print(json.dumps(pg_block, ensure_ascii=False, indent=2))
        return 0
    finally:
        subprocess.run(["docker", "rm", "-f", container_name], capture_output=True, check=False)


def measure_pg_mode(cid: str, q_rows: list[tuple[int, str, str]], mode: str) -> dict:
    # Use a single server-side PL/pgSQL DO block to avoid per-query docker/psql spawn overhead
    # and report true in-database query latency (ms) and exact Top-5 hits per query.
    stmts = [
        "CREATE TEMP TABLE bench_q (seq int PRIMARY KEY, exp_id int, exp_low text, q text);",
    ]
    for seq, (exp_id, exp_txt, q) in enumerate(q_rows):
        stmts.append(f"INSERT INTO bench_q VALUES ({seq}, {exp_id}, {esc_sql(exp_txt.lower())}, {esc_sql(q.lower())});")

    if mode == "gist":
        inner_sql = "SELECT id, name_low FROM orgs ORDER BY name_low <-> rec.q LIMIT 5"
    else:
        inner_sql = "SELECT id, name_low FROM orgs WHERE name_low % rec.q ORDER BY similarity(name_low, rec.q) DESC LIMIT 5"

    stmts.append(
        f"""
CREATE TEMP TABLE bench_out (seq int, ms double precision, hit int, cnt int);
DO $$
DECLARE
    rec RECORD;
    t0 timestamptz;
    t1 timestamptz;
    h int;
    c int;
BEGIN
    -- Warm-up first query
    SELECT q INTO rec FROM bench_q WHERE seq = 0;
    PERFORM 1 FROM ({inner_sql}) s;

    FOR rec IN SELECT * FROM bench_q ORDER BY seq LOOP
        t0 := clock_timestamp();
        SELECT count(*), COALESCE(max(CASE WHEN id = rec.exp_id OR name_low = rec.exp_low THEN 1 ELSE 0 END), 0)
          INTO c, h
          FROM ({inner_sql}) s;
        t1 := clock_timestamp();
        INSERT INTO bench_out VALUES (rec.seq, EXTRACT(EPOCH FROM (t1 - t0)) * 1000.0, h, c);
    END LOOP;
END $$;
SELECT seq, round(ms::numeric, 3), hit, cnt FROM bench_out ORDER BY seq;
"""
    )
    out = run_psql(cid, "\n".join(stmts))
    lats: list[float] = []
    hits5 = 0
    non_empty = 0
    for ln in out.splitlines():
        parts = ln.split("|")
        if len(parts) == 4 and parts[0].isdigit():
            lats.append(float(parts[1]))
            hits5 += int(parts[2])
            if int(parts[3]) > 0:
                non_empty += 1
    tot_s = sum(lats) / 1000.0
    return {
        "n_queries": len(lats),
        "p50_ms": round(percentile(lats, 50), 2),
        "p99_ms": round(percentile(lats, 99), 2),
        "mean_ms": round(statistics.mean(lats), 2),
        "qps": round(len(lats) / max(1e-9, tot_s), 1),
        "non_empty_pct": round(100.0 * non_empty / max(1, len(lats)), 1),
        "top5_hit_pct": round(100.0 * hits5 / max(1, len(lats)), 1),
    }


if __name__ == "__main__":
    raise SystemExit(main())
