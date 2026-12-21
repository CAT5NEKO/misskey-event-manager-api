package repository

import (
	"database/sql"

	"github.com/jmoiron/sqlx"
)

type namedExecutor interface {
	BindNamed(query string, arg interface{}) (string, []interface{}, error)
	QueryRowx(query string, args ...interface{}) *sqlx.Row
	Queryx(query string, args ...interface{}) (*sqlx.Rows, error)
	Exec(query string, args ...interface{}) (sql.Result, error)
}

func namedQueryRow(ext namedExecutor, query string, arg interface{}, dest ...interface{}) error {
	bound, args, err := ext.BindNamed(query, arg)
	if err != nil {
		return err
	}
	return ext.QueryRowx(bound, args...).Scan(dest...)
}

func namedGet(ext namedExecutor, dest interface{}, query string, arg interface{}) error {
	bound, args, err := ext.BindNamed(query, arg)
	if err != nil {
		return err
	}
	return ext.QueryRowx(bound, args...).StructScan(dest)
}

func namedQueryx(ext namedExecutor, query string, arg interface{}) (*sqlx.Rows, error) {
	bound, args, err := ext.BindNamed(query, arg)
	if err != nil {
		return nil, err
	}
	return ext.Queryx(bound, args...)
}

func namedExec(ext namedExecutor, query string, arg interface{}) (sql.Result, error) {
	bound, args, err := ext.BindNamed(query, arg)
	if err != nil {
		return nil, err
	}
	return ext.Exec(bound, args...)
}

func newSQLX(db *sql.DB) *sqlx.DB {
	return sqlx.NewDb(db, "postgres")
}
