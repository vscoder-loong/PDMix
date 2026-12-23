package sqlmodel

/*
#include <sqlite3.h>
#include <stdlib.h>

static int schemaStudioAllowSQL(void *state, int operation, const char *first,
	const char *second, const char *database, const char *origin) {
	switch (operation) {
	case SQLITE_TRANSACTION:
	case SQLITE_SAVEPOINT:
	case SQLITE_ATTACH:
	case SQLITE_DETACH:
		return SQLITE_DENY;
	case SQLITE_PRAGMA:
		if (second != NULL && first != NULL &&
			(sqlite3_stricmp(first, "foreign_keys") == 0 ||
			 sqlite3_stricmp(first, "writable_schema") == 0 ||
			 sqlite3_stricmp(first, "trusted_schema") == 0)) {
			return SQLITE_DENY;
		}
	}
	return SQLITE_OK;
}

static void schemaStudioGuardSQL(sqlite3 *db, int enabled) {
	sqlite3_set_authorizer(db, enabled ? schemaStudioAllowSQL : NULL, NULL);
}
*/
import "C"

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type QueryResult struct {
	Headers   []string `json:"headers"`
	Rows      [][]any  `json:"rows"`
	Truncated bool     `json:"truncated,omitempty"`
}

func SQLiteStatistics(path string, m schema.Model, tableID string) (schema.Model, error) {
	tables, err := dataTables(m, tableID)
	if err != nil {
		return schema.Model{}, err
	}
	db, err := openSQLite(path, C.SQLITE_OPEN_READONLY)
	if err != nil {
		return schema.Model{}, err
	}
	defer C.sqlite3_close(db)
	if err := sqliteExec(db, "PRAGMA query_only=ON; PRAGMA trusted_schema=OFF; BEGIN"); err != nil {
		return schema.Model{}, err
	}
	defer sqliteExec(db, "ROLLBACK")
	m.Tables = append([]schema.Table(nil), m.Tables...)
	for _, t := range tables {
		target := m.Table(t.ID)
		target.Columns = append([]schema.Column(nil), target.Columns...)
		const batchSize = 80
		for start := 0; start < len(t.Columns); start += batchSize {
			columns := target.Columns[start:min(start+batchSize, len(t.Columns))]
			projections := []string{"COUNT(*)"}
			for _, col := range columns {
				if strings.ContainsRune(col.Code, 0) || strings.ContainsRune(t.Code, 0) {
					return schema.Model{}, fmt.Errorf("无效的 SQLite 标识")
				}
				name := "src." + quoteIdentifier(col.Code, "sqlite")
				projections = append(projections, "COUNT("+name+")", "COUNT(DISTINCT "+name+")", "AVG(LENGTH(CAST("+name+" AS BLOB)))")
			}
			rows, err := (catalog{db}).query("SELECT " + strings.Join(projections, ", ") + " FROM main." + quoteIdentifier(t.Code, "sqlite") + " AS src")
			if err != nil {
				return schema.Model{}, fmt.Errorf("%s：%w", t.Label(), err)
			}
			values := rows[0]
			count, _ := strconv.ParseInt(values[0], 10, 64)
			for i := range columns {
				nonNull, _ := strconv.ParseInt(values[1+i*3], 10, 64)
				distinct, _ := strconv.ParseInt(values[2+i*3], 10, 64)
				avg, _ := strconv.ParseFloat(values[3+i*3], 64)
				columns[i].Statistics = &schema.ColumnStatistics{Rows: count, Nulls: count - nonNull, Distinct: distinct, AvgBytes: avg}
			}
		}
	}
	return m, nil
}

func openSQLite(path string, flags C.int) (*C.sqlite3, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return nil, fmt.Errorf("请选择 SQLite 数据库文件")
	}
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	var db *C.sqlite3
	rc := C.sqlite3_open_v2(name, &db, flags|C.SQLITE_OPEN_PRIVATECACHE, nil)
	if rc != C.SQLITE_OK {
		if db != nil {
			C.sqlite3_close(db)
		}
		return nil, fmt.Errorf("无法打开 SQLite：%s", C.GoString(C.sqlite3_errstr(rc)))
	}
	C.sqlite3_busy_timeout(db, 2500)
	return db, nil
}

func sqliteExec(db *C.sqlite3, script string) error {
	sql := C.CString(script)
	defer C.free(unsafe.Pointer(sql))
	if rc := C.sqlite3_exec(db, sql, nil, nil, nil); rc != C.SQLITE_OK {
		return fmt.Errorf("SQLite：%s", C.GoString(C.sqlite3_errmsg(db)))
	}
	return nil
}

func QuerySQLite(path, query string) (QueryResult, error) {
	result := QueryResult{Headers: []string{}, Rows: [][]any{}}
	if len(query) == 0 || len(query) > maxSQLSize || strings.ContainsRune(query, 0) {
		return result, fmt.Errorf("请输入有效的 SQL 查询")
	}
	db, err := openSQLite(path, C.SQLITE_OPEN_READONLY)
	if err != nil {
		return result, err
	}
	defer C.sqlite3_close(db)
	if err := sqliteExec(db, "PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
		return result, err
	}
	C.schemaStudioGuardSQL(db, 1)
	sql := C.CString(query)
	defer C.free(unsafe.Pointer(sql))
	var stmt *C.sqlite3_stmt
	var tail *C.char
	if C.sqlite3_prepare_v2(db, sql, -1, &stmt, &tail) != C.SQLITE_OK {
		return result, fmt.Errorf("SQLite：%s", C.GoString(C.sqlite3_errmsg(db)))
	}
	if stmt == nil {
		return result, fmt.Errorf("请输入一条查询")
	}
	defer C.sqlite3_finalize(stmt)
	var following *C.sqlite3_stmt
	if C.sqlite3_prepare_v2(db, tail, -1, &following, nil) != C.SQLITE_OK || following != nil {
		if following != nil {
			C.sqlite3_finalize(following)
		}
		return result, fmt.Errorf("数据浏览窗口每次执行一条查询")
	}
	if C.sqlite3_stmt_readonly(stmt) == 0 {
		return result, fmt.Errorf("数据浏览窗口只执行读取查询")
	}
	columns := C.sqlite3_column_count(stmt)
	for i := C.int(0); i < columns; i++ {
		result.Headers = append(result.Headers, C.GoString(C.sqlite3_column_name(stmt, i)))
	}
	for rc := C.sqlite3_step(stmt); rc != C.SQLITE_DONE; rc = C.sqlite3_step(stmt) {
		if rc != C.SQLITE_ROW {
			return result, fmt.Errorf("SQLite：%s", C.GoString(C.sqlite3_errmsg(db)))
		}
		if len(result.Rows) >= 1000 {
			result.Truncated = true
			break
		}
		row := make([]any, columns)
		for i := C.int(0); i < columns; i++ {
			switch C.sqlite3_column_type(stmt, i) {
			case C.SQLITE_NULL:
				row[i] = nil
			case C.SQLITE_INTEGER:
				row[i] = int64(C.sqlite3_column_int64(stmt, i))
			case C.SQLITE_FLOAT:
				row[i] = float64(C.sqlite3_column_double(stmt, i))
			case C.SQLITE_BLOB:
				row[i] = fmt.Sprintf("BLOB (%d 字节)", C.sqlite3_column_bytes(stmt, i))
			default:
				bytes := C.sqlite3_column_bytes(stmt, i)
				p := C.sqlite3_column_text(stmt, i)
				text := C.GoStringN((*C.char)(unsafe.Pointer(p)), min(bytes, 8192))
				if bytes > 8192 {
					text += "…"
				}
				row[i] = text
			}
		}
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

// ApplySQLite executes the supplied SQL atomically. Creation reserves a fresh
// path so a concurrent writer cannot cause the operation to replace a file.
func ApplySQLite(path, script string, create bool) error {
	return applySQLite(path, script, create, "")
}

func applySQLite(path, script string, create bool, signature string) error {
	if strings.TrimSpace(script) == "" || len(script) > maxSQLSize || strings.ContainsRune(script, 0) {
		return fmt.Errorf("请输入有效的 SQL 脚本")
	}
	committed := false
	if create {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		defer func() {
			if !committed {
				_ = os.Remove(path)
			}
		}()
		if err := file.Close(); err != nil {
			return err
		}
	}
	db, err := openSQLite(path, C.SQLITE_OPEN_READWRITE)
	if err != nil {
		return err
	}
	defer C.sqlite3_close(db)
	pragmas := "PRAGMA foreign_keys=ON; PRAGMA trusted_schema=OFF;"
	if signature != "" {
		pragmas = "PRAGMA foreign_keys=OFF; PRAGMA legacy_alter_table=ON; PRAGMA trusted_schema=OFF;"
	}
	if err := sqliteExec(db, pragmas+"BEGIN IMMEDIATE;"); err != nil {
		return err
	}
	defer func() {
		if !committed {
			_ = sqliteExec(db, "ROLLBACK")
		}
	}()
	if signature != "" {
		actual, err := sqliteSignature(catalog{db})
		if err != nil {
			return err
		}
		if actual != signature {
			return fmt.Errorf("数据库结构已经更改，请重新生成变更脚本")
		}
	}

	C.schemaStudioGuardSQL(db, 1)
	err = sqliteExec(db, script)
	C.schemaStudioGuardSQL(db, 0)
	if err != nil {
		return err
	}
	rows, err := (catalog{db}).query("PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		return fmt.Errorf("外键检查失败：表 %s 存在未匹配的引用", rows[0][0])
	}
	if err := sqliteExec(db, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

func sqliteSignature(c catalog) (string, error) {
	rows, err := c.query(`SELECT type, name, tbl_name, coalesce(sql, '')
		FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*' ORDER BY type,name`)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func PlanSQLiteFile(path string, target schema.Model) (Migration, error) {
	db, err := openSQLite(path, C.SQLITE_OPEN_READONLY)
	if err != nil {
		return Migration{}, err
	}
	defer C.sqlite3_close(db)
	if err := sqliteExec(db, "BEGIN"); err != nil {
		return Migration{}, err
	}
	defer sqliteExec(db, "ROLLBACK")
	c := catalog{db}
	current, err := c.readInTransaction(filepath.Base(path))
	if err != nil {
		return Migration{}, err
	}
	plan, err := PlanSQLite(current, target)
	if err != nil || plan.Script == "" {
		return plan, err
	}
	plan.Warnings = append(plan.Warnings, current.Source.Warnings...)
	if len(current.Source.Warnings) == 0 {
		plan.Signature, err = sqliteSignature(c)
	}
	return plan, err
}

func ApplySQLiteMigration(path string, plan Migration) error {
	if plan.Signature == "" {
		return fmt.Errorf("执行前需要针对当前数据库生成并核对变更脚本")
	}
	return applySQLite(path, plan.Script, false, plan.Signature)
}
