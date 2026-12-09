# PostgreSQL (`psql`) & pgAdmin Quick Reference

## 1. Connecting to Horizon PostgreSQL

### Via Docker (`psql`)
```bash
docker exec -it horizon-postgres psql -U horizon -d horizon_db
```

### Via Host `psql`
```bash
psql "postgres://horizon:horizon_dev_password@localhost:5432/horizon_db?sslmode=disable"
```

### Via Common pgAdmin (`http://localhost:5050`)
- **Login Email:** `admin@horizon.com`
- **Login Password:** `admin123`
- **Register Server -> Connection tab:**
  - **Host:** `postgres` *(or `host.docker.internal` for host-bound Postgres instances)*
  - **Port:** `5432`
  - **Maintenance database:** `horizon_db`
  - **Username:** `horizon`
  - **Password:** `horizon_dev_password`

---

## 2. Connect, Switch & Exit
| Command | Description |
| :--- | :--- |
| `\c <dbname>` | Switch to another database |
| `\c <dbname> <username>` | Switch database and user |
| `\conninfo` | Show current database, user, and connection info |
| `q` | Exit the pager view (after `\dt`, `SELECT`, etc.) |
| `\q` (or `Ctrl + D`) | Quit `psql` |

---

## 3. Inspect Databases, Tables & Objects
| Command | Description |
| :--- | :--- |
| `\l` (or `\l+`) | List all databases (`+` shows size & description) |
| `\dn` | List all schemas |
| `\dt` (or `\dt+`) | List all tables in the current schema (`+` shows size) |
| `\dt *.*` | List tables across all schemas |
| `\d <table>` (or `\d+ <table>`) | Describe table columns, types, constraints, indexes, triggers |
| `\di` | List all indexes |
| `\dv` | List all views |
| `\df` | List all functions |
| `\dT` | List custom data types / enums |
| `\dx` | List installed extensions (`pgcrypto`, `vector`) |
| `\du` | List all users / roles and privileges |

---

## 4. Pager & Output Formatting
| Command | Description |
| :--- | :--- |
| `\x` | Toggle expanded display (vertical key-value view for wide tables) |
| `\x auto` | Auto-switch to expanded view when output is too wide |
| `\pset pager off` | Disable pager (print everything directly) |
| `\H` | Toggle HTML output format |
| `\t` | Toggle tuples-only mode (hide headers and row counts) |

---

## 5. Running Queries, Files & History
| Command | Description |
| :--- | :--- |
| `\g` (or `;`) | Execute the current query buffer |
| `\e` | Open the current query in your default text editor |
| `\r` | Clear/reset the current query buffer |
| `\s` | Show command history |
| `\i <path/to/file.sql>` | Execute SQL statements from a file |
| `\timing` | Toggle query execution time display (ms) |
| `\watch 2` | Re-run the previous query every 2 seconds (`Ctrl + C` to stop) |

---

## 6. Import, Export & Logging
| Command | Description |
| :--- | :--- |
| `\o <output.txt>` | Send query results to a file (`\o` alone resets to stdout) |
| `\copy <table> TO 'file.csv' CSV HEADER` | Export a table to a local CSV file |
| `\copy <table> FROM 'file.csv' CSV HEADER` | Import a local CSV file into a table |

---

## 7. Help
| Command | Description |
| :--- | :--- |
| `\?` | List all `psql` backslash meta-commands |
| `\h` | List all SQL commands |
| `\h <SQL_COMMAND>` | Show syntax help for a specific SQL command (e.g., `\h SELECT`) |

