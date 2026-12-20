"""PostgreSQL compatibility check for Tempora's core and queue schemas.

Emits SQL for psql. Subcommands:
  schema up|down DIR   goose migrations from DIR, translated to PostgreSQL
  prepare DIR          PREPARE for every query in the Go files of DIR
                       (bound "?" placeholders become $n; queries built
                       from constant fragments are expanded)

The translation rules are the documented differences between the SQLite
schema and PostgreSQL (docs/POSTGRESQL_MIGRATION.md).
"""
import glob
import re
import sys

RULES = [
    (r'\)\s*STRICT\s*;', ');'),             # STRICT tables are SQLite-only
    (r'\bINTEGER\b', 'BIGINT'),             # SQLite INTEGER is 64-bit (ms timestamps)
    (r'\bBLOB\b', 'BYTEA'),
    (r'json_valid\((\w+)\)', r'\1 IS JSON'),  # SQL:2023 predicate, PostgreSQL 16+
]


def translate(sql):
    for pat, rep in RULES:
        sql = re.sub(pat, rep, sql)
    return sql


def schema(direction, d):
    files = sorted(glob.glob(d + '/*.sql'), reverse=(direction == 'down'))
    for f in files:
        text = open(f).read()
        up, _, down = text.partition('-- +goose Down')
        part = up.split('-- +goose Up', 1)[1] if direction == 'up' else down
        print(f"\\echo {direction} {f.split('/')[-1]}")
        print(translate(part))


def pg_params(q):
    n = [0]

    def ph(m):
        if m.group(1):
            return '$' + m.group(1)
        n[0] += 1
        return '$%d' % n[0]
    return re.sub(r'\?(\d*)', ph, ' '.join(q.split()))


def prepare(d):
    srcs = {f: open(f).read() for f in sorted(glob.glob(d + '/*.go')) if not f.endswith('_test.go')}
    consts = {}
    for s in srcs.values():
        for m in re.finditer(r'(\w+)\s*=\s*`([^`]*)`', s):
            consts[m.group(1)] = m.group(2)
    seen, n = set(), 0
    for f, s in srcs.items():
        found = []
        # Concatenations: `...` + name + `...` (constants or placeholders(n)).
        for m in re.finditer(r'`[^`]*`(?:\s*\+\s*(?:\w+\([^)]*\)|\w+)\s*\+\s*`[^`]*`)+', s):
            q = re.sub(r'`\s*\+\s*(\w+(?:\([^)]*\))?)\s*\+\s*`',
                       lambda mm: '?, ?' if mm.group(1).startswith('placeholders') else consts.get(mm.group(1), '<<?>>'),
                       m.group(0)).strip('`')
            found.append((m.start(), q))
        for m in re.finditer(r'`([^`]*)`', s):
            found.append((m.start(), m.group(1)))
        for pos, q in found:
            flat = ' '.join(q.split())
            if not re.match(r'(SELECT|UPDATE|DELETE|INSERT|WITH)\b', flat) or '<<?>>' in flat:
                continue
            if flat.count('(') != flat.count(')') or re.search(r'(WHERE|SELECT|RETURNING|IN \(|VALUES|AND)$', flat):
                continue  # fragment of a larger statement
            if flat in seen:
                continue
            seen.add(flat)
            n += 1
            print(f"\\echo {f.split('/')[-1]}:{s[:pos].count(chr(10)) + 1}")
            print(f"PREPARE q{n} AS {pg_params(flat)};")


if __name__ == '__main__':
    cmd = sys.argv[1]
    if cmd == 'schema':
        schema(sys.argv[2], sys.argv[3])
    elif cmd == 'prepare':
        prepare(sys.argv[2])
    else:
        sys.exit(__doc__)
