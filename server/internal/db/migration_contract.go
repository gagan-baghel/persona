package db

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// ErrContractMigration reports that an embedded migration contains non-expand-only DDL that can break N-1 builds
// running against the new schema during blue-green cutover or rolling upgrades.
var ErrContractMigration = errors.New("database migration contains non-expand-only contract DDL")

// MigrationSource holds one SQL migration file's name and contents for static contract inspection.
type MigrationSource struct {
	Name string
	SQL  string
}

// MigrationContractViolation describes a single destructive / contract DDL violation in a SQL migration.
type MigrationContractViolation struct {
	Part      string
	Migration string
	Rule      string
	Detail    string
}

func (v MigrationContractViolation) String() string {
	return fmt.Sprintf("migration contract: %s/%s [%s]: %s", v.Part, v.Migration, v.Rule, v.Detail)
}

// historicalContractAllowlist freezes the five legacy migrations that predate expand-only enforcement.
// Must match HISTORICAL_ALLOWLIST in scripts/ci/migration_contract_check.py. Never add new entries.
var historicalContractAllowlist = map[string]bool{
	"hub/0091_phone_tools_device.sql":          true,
	"manager/0471_inbox_json.sql":              true,
	"manager/0551_usage_by_agent.sql":          true,
	"manager/20261126153844_usage_by_dir.sql":  true,
	"manager/20261130121000_todo_topology.sql": true,
}

const (
	sqlTableNamePat = `((?:"[^"]+"|[A-Za-z_][A-Za-z0-9_]*)(?:\.(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_]*))?)`
	sqlIdentPat     = `("[^"]+"|[A-Za-z_][A-Za-z0-9_$]*)`
)

var (
	reDollarTag      = lazyre.New(`^\$(?:[A-Za-z_][A-Za-z0-9_]*)?\$`)
	reCreateTable    = lazyre.New(`(?i)^\s*create\s+(?:(temporary|temp|unlogged)\s+)?table\s+(?:if\s+not\s+exists\s+)?` + sqlTableNamePat + `\s*\(`)
	reDropTable      = lazyre.New(`(?is)^\s*drop\s+table\s+(?:if\s+exists\s+)?(.*?)(?:\s+(?:cascade|restrict))?\s*$`)
	reTruncateTable  = lazyre.New(`(?i)^\s*truncate\s+(?:table\s+)?(?:only\s+)?` + sqlTableNamePat)
	reAlterTableHead = lazyre.New(`(?is)^\s*alter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?` + sqlTableNamePat + `\s+(.*)$`)
	reDoBlock        = lazyre.New(`(?i)^\s*do\b`)
	reCreateFunc     = lazyre.New(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:function|procedure)\b`)
	reInlineCheck    = lazyre.New(`(?i)\b(?:constraint\s+` + sqlIdentPat + `\s+)?check\s*\(`)
	reCheckIn        = lazyre.New(`(?is)^\s*(?:\(\s*)*` + sqlIdentPat + `\s+in\s*\(([^)]*)\)\s*(?:\)\s*)*$`)
	reStringLiteral  = lazyre.New(`'((?:[^']|'')*)'`)
	reLeadingWord    = lazyre.New(`^([A-Za-z_]*)`)
	rePlpgsqlWrap    = lazyre.New(`(?is)^(?:declare\b.*?\bbegin|begin|else|loop|end\s+if|end\s+loop|if\b.*?\bthen)\s+`)
	reColDef         = lazyre.New(`(?s)^\s*` + sqlIdentPat + `\s+(.*)$`)
	reHasDefault     = lazyre.New(`(?i)\bdefault\b`)
	reHasGenerated   = lazyre.New(`(?i)\bgenerated\s+always\s+as\s*\(`)
	reHasNotNull     = lazyre.New(`(?i)\bnot\s+null\b`)
	reTablePK        = lazyre.New(`(?i)^constraint\s+` + sqlIdentPat + `\s+primary\s+key\b`)
	reTableCheck     = lazyre.New(`(?i)^(?:constraint\s+` + sqlIdentPat + `\s+)?check\s*\(`)
	reRenameTable    = lazyre.New(`(?i)^rename\s+to\s+` + sqlTableNamePat + `\s*$`)
	reRenameConstr   = lazyre.New(`(?i)^rename\s+constraint\s+` + sqlIdentPat + `\s+to\s+` + sqlIdentPat + `\s*$`)
	reRenameColumn   = lazyre.New(`(?i)^rename\s+(?:column\s+)?` + sqlIdentPat + `\s+to\s+` + sqlIdentPat + `\s*$`)
	reDropConstraint = lazyre.New(`(?i)^drop\s+constraint\s+(?:if\s+exists\s+)?` + sqlIdentPat)
	reDropColumn     = lazyre.New(`(?i)^drop\s+(?:column\s+)?(?:if\s+exists\s+)?` + sqlIdentPat)
	reAlterColType   = lazyre.New(`(?i)^alter\s+(?:column\s+)?` + sqlIdentPat + `\s+(?:set\s+data\s+)?type\b`)
	reAlterSetDef    = lazyre.New(`(?i)^alter\s+(?:column\s+)?` + sqlIdentPat + `\s+set\s+default\b`)
	reAlterDropDef   = lazyre.New(`(?i)^alter\s+(?:column\s+)?` + sqlIdentPat + `\s+drop\s+default\b`)
	reAlterSetNN     = lazyre.New(`(?i)^alter\s+(?:column\s+)?` + sqlIdentPat + `\s+set\s+not\s+null\b`)
	reAddCheck       = lazyre.New(`(?i)^add\s+(?:constraint\s+` + sqlIdentPat + `\s+)?check\s*\(`)
	reAddPK          = lazyre.New(`(?i)^add\s+(?:constraint\s+` + sqlIdentPat + `\s+)?primary\s+key\b`)
	reAddOtherConstr = lazyre.New(`(?i)^add\s+(?:constraint|unique|foreign|exclude)\b`)
	reAddColumn      = lazyre.New(`(?is)^add\s+(?:column\s+)?(?:if\s+not\s+exists\s+)?(.*)$`)
	// Gap rules (see checkMigrationSourcesAgainst).
	reCreateTrigger   = lazyre.New(`(?is)^\s*create\s+(?:or\s+replace\s+)?(?:constraint\s+)?trigger\s+` + sqlIdentPat + `\s+.*?\bon\s+(?:only\s+)?` + sqlTableNamePat)
	reCreateUniqueIdx = lazyre.New(`(?i)^\s*create\s+unique\s+index\s+(?:concurrently\s+)?(?:if\s+not\s+exists\s+)?(?:(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*)\s+)?on\s+(?:only\s+)?` + sqlTableNamePat)
	reReplaceFunc     = lazyre.New(`(?i)^\s*create\s+or\s+replace\s+(?:function|procedure)\b`)
	reDropFuncTrigger = lazyre.New(`(?i)^\s*drop\s+(?:function|procedure|trigger)\b`)
	reCreateRoutine   = lazyre.New(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:function|procedure)\s+` + sqlTableNamePat + `\s*\(`)
	reDropRoutines    = lazyre.New(`(?is)^\s*drop\s+(?:function|procedure)\s+(?:if\s+exists\s+)?(.*?)(?:\s+(?:cascade|restrict))?\s*$`)
	reRoutineRef      = lazyre.New(`(?s)^\s*` + sqlTableNamePat + `\s*(?:\(.*\))?\s*$`)
	reDropTrigger     = lazyre.New(`(?is)^\s*drop\s+trigger\s+(?:if\s+exists\s+)?` + sqlIdentPat + `\s+on\s+(?:only\s+)?` + sqlTableNamePat + `(?:\s+(?:cascade|restrict))?\s*$`)
	reDeleteFrom      = lazyre.New(`(?is)^\s*delete\s+from\s+(?:only\s+)?` + sqlTableNamePat)
	reUpdateStmt      = lazyre.New(`(?is)^\s*update\s+(?:only\s+)?` + sqlTableNamePat + `\s+set\s+(.*)$`)
	reUpdateClauseEnd = lazyre.New(`(?i)\b(?:where|from|returning)\b`)
	reAssignColumn    = lazyre.New(`(?s)^\s*` + sqlIdentPat + `\s*=`)
)

// CheckEmbeddedMigrations inspects every embedded migration in sets against the expand-only SQL contract rules.
func CheckEmbeddedMigrations(sets Sets) ([]MigrationContractViolation, error) {
	if sets == 0 || sets&^AllSets != 0 {
		return nil, fmt.Errorf("db.CheckEmbeddedMigrations: bad migration sets %d", sets)
	}
	var parts []string
	for _, sd := range setDirs {
		if sets&sd.set != 0 {
			parts = append(parts, sd.part)
		}
	}
	plan, err := planMigrations(migrations, parts)
	if err != nil {
		return nil, err
	}
	var all []MigrationContractViolation
	for _, part := range parts {
		files := plan[part]
		sources := make([]MigrationSource, 0, len(files))
		for _, f := range files {
			raw, err := fs.ReadFile(migrations, "migrations/"+part+"/"+f.name)
			if err != nil {
				return nil, fmt.Errorf("read embedded migration %s/%s: %w", part, f.name, err)
			}
			sources = append(sources, MigrationSource{Name: f.name, SQL: string(raw)})
		}
		all = append(all, CheckMigrationSources(part, sources)...)
	}
	return all, nil
}

// CheckTrackMigrations inspects the embedded migrations for a single upgrade track (hub or manager).
func CheckTrackMigrations(track MigrationTrack) ([]MigrationContractViolation, error) {
	switch track {
	case HubMigrationTrack():
		return CheckEmbeddedMigrations(HubSet)
	case ManagerMigrationTrack():
		return CheckEmbeddedMigrations(ManagerSet)
	default:
		return nil, fmt.Errorf("db.CheckTrackMigrations: unknown migration track %q", track.String())
	}
}

// CheckMigrationSources replays ordered SQL migrations for one part and returns any non-expand-only violations. A
// migration the gap rules check is one not in migrationGrandfathered (the migrations that had shipped).
func CheckMigrationSources(part string, sources []MigrationSource) []MigrationContractViolation {
	return checkMigrationSourcesAgainst(part, sources, migrationGrandfathered)
}

// checkMigrationSourcesAgainst is CheckMigrationSources with the shipped set given: the gap rules check every source
// whose "part/name" key is not in shipped.
func checkMigrationSourcesAgainst(part string, sources []MigrationSource, shipped map[string]bool) []MigrationContractViolation {
	checker := &sqlContractChecker{tables: map[string]*sqlTableState{}, objects: map[string]bool{}}
	var violations []MigrationContractViolation
	for _, src := range sources {
		gap := !shipped[part+"/"+src.Name]
		violations = append(violations, checker.checkFile(part, src.Name, src.SQL, gap)...)
	}
	return violations
}

type sqlCheckIn struct {
	col    string
	values map[string]bool
}

type sqlTableState struct {
	name     string
	defaults map[string]bool
	pkNames  map[string]bool
	checkIns map[string]sqlCheckIn
	fresh    bool // created by a gap-checked migration: N-1 has never seen the table
}

func newSQLTableState(name string) *sqlTableState {
	return &sqlTableState{
		name:     name,
		defaults: map[string]bool{},
		pkNames:  map[string]bool{name + "_pkey": true},
		checkIns: map[string]sqlCheckIn{},
	}
}

func (t *sqlTableState) defaultCheckName(col string) string {
	base := t.name + "_" + col + "_check"
	name := base
	for n := 1; ; n++ {
		if _, exists := t.checkIns[name]; !exists {
			return name
		}
		name = fmt.Sprintf("%s%d", base, n)
	}
}

type sqlContractChecker struct {
	tables map[string]*sqlTableState
	// objects are the functions ("routine:<name>") and triggers ("trigger:<table>.<name>") the migrations so far have
	// created. N-1 has only these, so replacing or dropping anything else changes nothing it depends on.
	objects map[string]bool
}

func (c *sqlContractChecker) table(name string) *sqlTableState {
	t := c.tables[name]
	if t == nil {
		t = newSQLTableState(name)
		c.tables[name] = t
	}
	return t
}

// checkFile checks one migration. gap: the gap rules apply (the migration has not shipped).
func (c *sqlContractChecker) checkFile(part, name, sqlText string, gap bool) []MigrationContractViolation {
	var findings []MigrationContractViolation
	tempTables := map[string]bool{}
	type tableCol struct{ table, col string }
	setDefaultCols := map[tableCol]bool{}
	var deferredSetNN []tableCol
	droppedChecks := map[tableCol]sqlCheckIn{}
	droppedChecksByCol := map[tableCol]map[string]bool{}

	add := func(rule, detail string) {
		findings = append(findings, MigrationContractViolation{
			Part: part, Migration: name, Rule: rule, Detail: detail,
		})
	}
	addedCols := map[tableCol]bool{} // (table, col) added by ADD COLUMN in this file: an UPDATE may set them
	// oldTable: gap rules apply and N-1 may already read the table (it is not created by a gap-checked migration).
	oldTable := func(table string) bool {
		t := c.tables[table]
		return gap && (t == nil || !t.fresh)
	}
	// A function or trigger no earlier migration created is new to N-1, as a table is. Replacing or dropping it in
	// this file (a DROP ... IF EXISTS ahead of its CREATE included) changes nothing N-1 depends on. One an earlier
	// migration created is checked, since that migration may have shipped.
	newHere := map[string]bool{}
	created := func(key string) {
		if !c.objects[key] {
			c.objects[key], newHere[key] = true, true
		}
	}
	hadBefore := func(key string) bool { return c.objects[key] && !newHere[key] }
	// dropsOld: the DROP FUNCTION / PROCEDURE / TRIGGER removes one an earlier migration created, or names one in a
	// form this checker cannot read.
	dropsOld := func(code string) bool {
		if m := reDropTrigger.FindStringSubmatch(code); m != nil {
			return hadBefore("trigger:" + sqlBare(m[2]) + "." + sqlIdent(m[1]))
		}
		m := reDropRoutines.FindStringSubmatch(code)
		if m == nil {
			return true
		}
		for _, item := range sqlSplitTop(m[1]) {
			ref := reRoutineRef.FindStringSubmatch(item)
			if ref == nil || hadBefore("routine:"+sqlBare(ref[1])) {
				return true
			}
		}
		return false
	}

	recordColumn := func(table *sqlTableState, def string, checkNotNull bool) {
		m := reColDef.FindStringSubmatch(def)
		if m == nil {
			return
		}
		col, rest := sqlIdent(m[1]), m[2]
		unquoted := sqlBlankQuotes(rest)
		hasDef := reHasDefault.MatchString(unquoted)
		hasGen := reHasGenerated.MatchString(unquoted)
		hasNN := reHasNotNull.MatchString(unquoted)
		table.defaults[col] = hasDef || hasGen
		if checkNotNull {
			addedCols[tableCol{table.name, col}] = true
			if gap && !table.fresh && reInlineCheck.MatchString(unquoted) {
				add("add_check_constraint",
					fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s with a CHECK can reject N-1 writes", table.name, col))
			}
		}
		if checkNotNull && hasNN && !hasDef && !hasGen {
			add("add_not_null_no_default",
				fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s NOT NULL without DEFAULT breaks N-1 inserts", table.name, col))
		}
		for _, loc := range reInlineCheck.FindAllStringSubmatchIndex(unquoted, -1) {
			openIdx := loc[1] - 1
			closeIdx := sqlMatchingParen(rest, openIdx)
			if closeIdx > openIdx {
				if parsed, ok := sqlParseCheckIn(rest[openIdx+1 : closeIdx]); ok {
					cname := table.defaultCheckName(col)
					if loc[2] >= 0 && loc[3] > loc[2] {
						cname = sqlIdent(unquoted[loc[2]:loc[3]])
					}
					table.checkIns[cname] = parsed
				}
			}
		}
	}

	var handleStatement func(raw string)
	handleStatement = func(raw string) {
		code := strings.TrimSpace(sqlStripComments(raw))
		if m := reCreateRoutine.FindStringSubmatch(code); m != nil {
			key := "routine:" + sqlBare(m[1])
			if gap && reReplaceFunc.MatchString(code) && hadBefore(key) {
				add("replace_function", "CREATE OR REPLACE FUNCTION changes behaviour N-1 depends on")
			}
			created(key)
		} else if gap && reReplaceFunc.MatchString(code) {
			add("replace_function", "CREATE OR REPLACE FUNCTION changes behaviour N-1 depends on")
		}
		if gap && reDropFuncTrigger.MatchString(code) && dropsOld(code) {
			add("drop_function_or_trigger", "DROP FUNCTION / TRIGGER removes behaviour N-1 depends on")
		}
		if code == "" || reCreateFunc.MatchString(code) {
			return
		}
		if reDoBlock.MatchString(code) {
			for _, body := range sqlExtractDollarBodies(code) {
				for _, inner := range sqlSplitStatements(body) {
					cleaned := sqlStripPlpgsqlWrappers(sqlStripComments(inner))
					if cleaned != "" {
						handleStatement(cleaned)
					}
				}
			}
			return
		}

		if m := reCreateTable.FindStringSubmatchIndex(code); m != nil {
			qual := ""
			if m[2] >= 0 && m[3] > m[2] {
				qual = strings.ToLower(code[m[2]:m[3]])
			}
			tname := sqlBare(code[m[4]:m[5]])
			if qual == "temp" || qual == "temporary" {
				tempTables[tname] = true
			}
			isNew := c.tables[tname] == nil
			table := c.table(tname)
			if gap && isNew {
				table.fresh = true
			}
			openIdx := strings.IndexByte(code[m[1]-1:], '(')
			if openIdx >= 0 {
				openIdx += m[1] - 1
				closeIdx := sqlMatchingParen(code, openIdx)
				if closeIdx > openIdx {
					for _, item := range sqlSplitTop(code[openIdx+1 : closeIdx]) {
						first := strings.ToLower(reLeadingWord.FindString(item))
						if sqlIsTableConstraintWord(first) {
							if pk := reTablePK.FindStringSubmatch(item); pk != nil {
								table.pkNames[sqlIdent(pk[1])] = true
							}
							if chk := reTableCheck.FindStringSubmatchIndex(item); chk != nil {
								op := chk[1] - 1
								cl := sqlMatchingParen(item, op)
								if cl > op {
									if parsed, ok := sqlParseCheckIn(item[op+1 : cl]); ok {
										cname := table.defaultCheckName(parsed.col)
										if chk[2] >= 0 && chk[3] > chk[2] {
											cname = sqlIdent(item[chk[2]:chk[3]])
										}
										table.checkIns[cname] = parsed
									}
								}
							}
						} else {
							recordColumn(table, item, false)
						}
					}
				}
			}
			return
		}

		if m := reCreateTrigger.FindStringSubmatch(code); m != nil {
			created("trigger:" + sqlBare(m[2]) + "." + sqlIdent(m[1]))
			if oldTable(sqlBare(m[2])) {
				add("create_trigger", fmt.Sprintf("CREATE TRIGGER on %s changes writes N-1 makes", sqlBare(m[2])))
				return
			}
		}
		if m := reCreateUniqueIdx.FindStringSubmatch(code); m != nil {
			if oldTable(sqlBare(m[1])) {
				add("create_unique_index", fmt.Sprintf("CREATE UNIQUE INDEX on %s can reject N-1 writes", sqlBare(m[1])))
				return
			}
		}
		if m := reDeleteFrom.FindStringSubmatch(code); m != nil {
			if oldTable(sqlBare(m[1])) {
				add("data_delete", fmt.Sprintf("DELETE FROM %s removes rows N-1 reads", sqlBare(m[1])))
			}
			return
		}
		if m := reUpdateStmt.FindStringSubmatch(code); m != nil {
			updTable := sqlBare(m[1])
			clause := m[2]
			if end := reUpdateClauseEnd.FindStringIndex(sqlBlankQuotes(clause)); end != nil {
				clause = clause[:end[0]]
			}
			for _, part := range sqlSplitTop(clause) {
				assign := reAssignColumn.FindStringSubmatch(part)
				if assign == nil {
					if gap {
						add("data_update", fmt.Sprintf("UPDATE %s has an assignment that cannot be checked", updTable))
					}
					continue
				}
				col := sqlIdent(assign[1])
				if oldTable(updTable) && !addedCols[tableCol{updTable, col}] {
					add("data_update", fmt.Sprintf("UPDATE %s SET %s rewrites a column N-1 reads", updTable, col))
				}
			}
			return
		}

		if m := reDropTable.FindStringSubmatch(code); m != nil {
			for rawTarget := range strings.SplitSeq(m[1], ",") {
				target := strings.TrimSpace(rawTarget)
				if target == "" {
					continue
				}
				tname := sqlBare(target)
				if !tempTables[tname] {
					add("drop_table", fmt.Sprintf("DROP TABLE %s breaks N-1 queries", tname))
				}
				delete(c.tables, tname)
			}
			return
		}

		if m := reTruncateTable.FindStringSubmatch(code); m != nil {
			add("truncate_table", fmt.Sprintf("TRUNCATE %s destroys live data read by N-1", sqlBare(m[1])))
			return
		}

		alter := reAlterTableHead.FindStringSubmatch(code)
		if alter == nil {
			return
		}
		tname := sqlBare(alter[1])
		table := c.table(tname)
		for _, action := range sqlSplitTop(alter[2]) {
			unquoted := sqlBlankQuotes(action)
			if m := reRenameTable.FindStringSubmatch(action); m != nil {
				newName := sqlBare(m[1])
				add("rename_table", fmt.Sprintf("ALTER TABLE %s RENAME TO %s breaks N-1 queries", tname, newName))
				delete(c.tables, tname)
				table.name = newName
				c.tables[newName] = table
				tname = newName
				continue
			}
			if m := reRenameConstr.FindStringSubmatch(action); m != nil {
				oldC, newC := sqlIdent(m[1]), sqlIdent(m[2])
				if prev, ok := table.checkIns[oldC]; ok {
					delete(table.checkIns, oldC)
					table.checkIns[newC] = prev
				}
				if table.pkNames[oldC] {
					delete(table.pkNames, oldC)
					table.pkNames[newC] = true
				}
				continue
			}
			if m := reRenameColumn.FindStringSubmatch(action); m != nil {
				oldCol, newCol := sqlIdent(m[1]), sqlIdent(m[2])
				add("rename_column", fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s breaks N-1 queries", tname, oldCol, newCol))
				if def, ok := table.defaults[oldCol]; ok {
					delete(table.defaults, oldCol)
					table.defaults[newCol] = def
				}
				continue
			}
			if m := reDropConstraint.FindStringSubmatch(action); m != nil {
				cname := sqlIdent(m[1])
				if strings.HasSuffix(cname, "_pkey") || table.pkNames[cname] {
					add("drop_primary_key", fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s changes primary key assumptions for N-1", tname, cname))
				}
				if prev, ok := table.checkIns[cname]; ok {
					delete(table.checkIns, cname)
					droppedChecks[tableCol{tname, cname}] = prev
					droppedChecksByCol[tableCol{tname, prev.col}] = prev.values
				}
				continue
			}
			if m := reDropColumn.FindStringSubmatch(action); m != nil {
				first := strings.ToLower(m[1])
				if first != "constraint" && first != "default" {
					col := sqlIdent(m[1])
					add("drop_column", fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s breaks N-1 queries", tname, col))
					delete(table.defaults, col)
					continue
				}
			}
			if m := reAlterColType.FindStringSubmatch(unquoted); m != nil {
				col := sqlIdent(m[1])
				add("alter_column_type", fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE rewrites column type and breaks N-1", tname, col))
				continue
			}
			if m := reAlterSetDef.FindStringSubmatch(unquoted); m != nil {
				col := sqlIdent(m[1])
				table.defaults[col] = true
				setDefaultCols[tableCol{tname, col}] = true
				continue
			}
			if m := reAlterDropDef.FindStringSubmatch(unquoted); m != nil {
				table.defaults[sqlIdent(m[1])] = false
				continue
			}
			if m := reAlterSetNN.FindStringSubmatch(unquoted); m != nil {
				col := sqlIdent(m[1])
				if !table.defaults[col] {
					deferredSetNN = append(deferredSetNN, tableCol{tname, col})
				}
				continue
			}
			if m := reAddCheck.FindStringSubmatchIndex(action); m != nil {
				replacedCheckIn := false
				op := m[1] - 1
				cl := sqlMatchingParen(action, op)
				if cl > op {
					if parsed, ok := sqlParseCheckIn(action[op+1 : cl]); ok {
						cname := table.defaultCheckName(parsed.col)
						if m[2] >= 0 && m[3] > m[2] {
							cname = sqlIdent(action[m[2]:m[3]])
						}
						var prevVals map[string]bool
						if prev, ok := droppedChecks[tableCol{tname, cname}]; ok && prev.col == parsed.col {
							prevVals = prev.values
						} else if vals, ok := droppedChecksByCol[tableCol{tname, parsed.col}]; ok {
							prevVals = vals
						}
						if len(prevVals) > 0 {
							replacedCheckIn = true
							var removed []string
							for v := range prevVals {
								if !parsed.values[v] {
									removed = append(removed, v)
								}
							}
							if len(removed) > 0 {
								slices.Sort(removed)
								add("narrow_check_constraint",
									fmt.Sprintf("ALTER TABLE %s narrows CHECK on %s (removed %s) which breaks N-1 writes",
										tname, parsed.col, strings.Join(removed, ", ")))
							}
						}
						table.checkIns[cname] = parsed
					}
				}
				if oldTable(tname) && !replacedCheckIn {
					add("add_check_constraint", fmt.Sprintf("ALTER TABLE %s ADD CHECK can reject N-1 writes", tname))
				}
				continue
			}
			if m := reAddPK.FindStringSubmatch(action); m != nil {
				if m[1] != "" {
					table.pkNames[sqlIdent(m[1])] = true
				}
				continue
			}
			if reAddOtherConstr.MatchString(unquoted) {
				if oldTable(tname) {
					words := strings.Fields(action)
					if len(words) > 4 {
						words = words[:4]
					}
					add("add_constraint_unique_fk_exclude",
						fmt.Sprintf("ALTER TABLE %s %s can reject N-1 writes", tname, strings.Join(words, " ")))
				}
				continue
			}
			if m := reAddColumn.FindStringSubmatch(action); m != nil {
				recordColumn(table, m[1], true)
			}
		}
	}

	for _, stmt := range sqlSplitStatements(sqlText) {
		handleStatement(stmt)
	}
	for _, tc := range deferredSetNN {
		if !setDefaultCols[tc] && !c.table(tc.table).defaults[tc.col] {
			add("set_not_null_no_default",
				fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s SET NOT NULL without DEFAULT breaks N-1 inserts", tc.table, tc.col))
		}
	}
	// A table is new to N-1 only in the migration that creates it: freshness does not outlive this file (see the
	// Python checker's note), so a later migration altering the table is checked as an ALTER of an existing table.
	for _, t := range c.tables {
		t.fresh = false
	}
	if historicalContractAllowlist[part+"/"+name] {
		return nil
	}
	return findings
}

func sqlIsTableConstraintWord(word string) bool {
	switch word {
	case "constraint", "check", "primary", "unique", "foreign", "exclude", "like":
		return true
	}
	return false
}

func sqlIdent(tok string) string {
	tok = strings.TrimSpace(tok)
	if len(tok) >= 2 && tok[0] == '"' && tok[len(tok)-1] == '"' {
		return strings.ReplaceAll(tok[1:len(tok)-1], `""`, `"`)
	}
	return strings.ToLower(tok)
}

func sqlBare(name string) string {
	if idx := strings.LastIndexByte(name, '.'); idx >= 0 {
		name = name[idx+1:]
	}
	return sqlIdent(name)
}

func sqlQuoteEnd(s string, start int, quote byte) int {
	for i := start + 1; i < len(s); i++ {
		if s[i] == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

func sqlDollarTag(s string, start int) string {
	return reDollarTag.FindString(s[start:])
}

func sqlStripComments(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "--"):
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				return out.String()
			}
			i += nl
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return out.String()
			}
			out.WriteByte(' ')
			i += 2 + end + 2
		case s[i] == '\'' || s[i] == '"':
			end := sqlQuoteEnd(s, i, s[i])
			out.WriteString(s[i:end])
			i = end
		case s[i] == '$':
			if tag := sqlDollarTag(s, i); tag != "" {
				end := strings.Index(s[i+len(tag):], tag)
				if end < 0 {
					out.WriteString(s[i:])
					return out.String()
				}
				next := i + len(tag) + end + len(tag)
				out.WriteString(s[i:next])
				i = next
			} else {
				out.WriteByte(s[i])
				i++
			}
		default:
			out.WriteByte(s[i])
			i++
		}
	}
	return out.String()
}

func sqlBlankQuotes(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\'' {
			end := sqlQuoteEnd(s, i, '\'')
			for range end - i {
				out.WriteByte(' ')
			}
			i = end
		} else {
			out.WriteByte(s[i])
			i++
		}
	}
	return out.String()
}

func sqlSplitStatements(s string) []string {
	var stmts []string
	var cur strings.Builder
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "--"):
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				cur.WriteString(s[i:])
				i = len(s)
			} else {
				cur.WriteString(s[i : i+nl])
				i += nl
			}
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				cur.WriteString(s[i:])
				i = len(s)
			} else {
				next := i + 2 + end + 2
				cur.WriteString(s[i:next])
				i = next
			}
		case s[i] == '\'' || s[i] == '"':
			end := sqlQuoteEnd(s, i, s[i])
			cur.WriteString(s[i:end])
			i = end
		case s[i] == '$':
			if tag := sqlDollarTag(s, i); tag != "" {
				end := strings.Index(s[i+len(tag):], tag)
				if end < 0 {
					cur.WriteString(s[i:])
					i = len(s)
				} else {
					next := i + len(tag) + end + len(tag)
					cur.WriteString(s[i:next])
					i = next
				}
			} else {
				cur.WriteByte(s[i])
				i++
			}
		case s[i] == ';':
			stmt := cur.String()
			if strings.TrimSpace(sqlStripComments(stmt)) != "" {
				stmts = append(stmts, stmt)
			}
			cur.Reset()
			i++
		default:
			cur.WriteByte(s[i])
			i++
		}
	}
	if tail := cur.String(); strings.TrimSpace(sqlStripComments(tail)) != "" {
		stmts = append(stmts, tail)
	}
	return stmts
}

func sqlSplitTop(s string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\'' || c == '"' {
			end := sqlQuoteEnd(s, i, c)
			cur.WriteString(s[i:end])
			i = end
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
		}
		if c == ',' && depth == 0 {
			if part := strings.TrimSpace(cur.String()); part != "" {
				parts = append(parts, part)
			}
			cur.Reset()
		} else {
			cur.WriteByte(c)
		}
		i++
	}
	if part := strings.TrimSpace(cur.String()); part != "" {
		parts = append(parts, part)
	}
	return parts
}

func sqlMatchingParen(s string, start int) int {
	depth := 0
	for i := start; i < len(s); {
		c := s[i]
		if c == '\'' || c == '"' {
			i = sqlQuoteEnd(s, i, c)
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

func sqlExtractDollarBodies(s string) []string {
	var bodies []string
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\'' || c == '"' {
			i = sqlQuoteEnd(s, i, c)
			continue
		}
		if c == '$' {
			if tag := sqlDollarTag(s, i); tag != "" {
				end := strings.Index(s[i+len(tag):], tag)
				if end >= 0 {
					bodies = append(bodies, s[i+len(tag):i+len(tag)+end])
					i += len(tag) + end + len(tag)
					continue
				}
			}
		}
		i++
	}
	return bodies
}

func sqlStripPlpgsqlWrappers(s string) string {
	text := strings.TrimSpace(s)
	for {
		loc := rePlpgsqlWrap.FindStringIndex(text)
		if loc == nil {
			return text
		}
		text = strings.TrimSpace(text[loc[1]:])
	}
}

func sqlParseCheckIn(expr string) (sqlCheckIn, bool) {
	m := reCheckIn.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil {
		return sqlCheckIn{}, false
	}
	col := sqlIdent(m[1])
	matches := reStringLiteral.FindAllStringSubmatch(m[2], -1)
	if len(matches) == 0 {
		return sqlCheckIn{}, false
	}
	vals := make(map[string]bool, len(matches))
	for _, sm := range matches {
		vals[strings.ReplaceAll(sm[1], "''", "'")] = true
	}
	return sqlCheckIn{col: col, values: vals}, true
}
