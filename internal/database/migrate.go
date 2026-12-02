package database

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func MigrateUp(ctx context.Context,pool *pgxpool.Pool) error {
	return migrateUp(ctx,pool,migrationFiles)
}
func MigrateDownOne(ctx context.Context,pool *pgxpool.Pool) error {
	return migrateDownOne(ctx,pool,migrationFiles)
}
func migrateUp(ctx context.Context,pool *pgxpool.Pool,files fs.FS) error {
	if _,err:=pool.Exec(ctx,`CREATE TABLE IF NOT EXISTS schema_migrations (version BIGINT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`);err!=nil{return fmt.Errorf("create migration ledger: %w",err)}
	entries,err:=fs.ReadDir(files,"migrations");if err!=nil{return fmt.Errorf("read migrations: %w",err)}
	var ups []string
	for _,entry:=range entries { name:=entry.Name(); if !entry.IsDir()&&strings.HasSuffix(name,".up.sql"){ups=append(ups,name)} }
	sort.Strings(ups)
	for _,name:=range ups {
		version,err:=migrationVersion(name);if err!=nil{return err}
		var exists bool
		if err=pool.QueryRow(ctx,"SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)",version).Scan(&exists);err!=nil{return fmt.Errorf("check migration %d: %w",version,err)}
		if exists{continue}
		sql,err:=fs.ReadFile(files,"migrations/"+name);if err!=nil{return fmt.Errorf("read %s: %w",name,err)}
		tx,err:=pool.Begin(ctx);if err!=nil{return fmt.Errorf("begin migration %d: %w",version,err)}
		if _,err=tx.Exec(ctx,string(sql));err==nil{_,err=tx.Exec(ctx,"INSERT INTO schema_migrations(version) VALUES($1)",version)}
		if err!=nil{_ = tx.Rollback(ctx);return fmt.Errorf("apply migration %d: %w",version,err)}
		if err=tx.Commit(ctx);err!=nil{return fmt.Errorf("commit migration %d: %w",version,err)}
	}
	return nil
}
func migrateDownOne(ctx context.Context,pool *pgxpool.Pool,files fs.FS) error {
	var version int64
	err:=pool.QueryRow(ctx,"SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&version)
	if err!=nil { if err.Error()=="no rows in result set"{return nil};return fmt.Errorf("read latest migration: %w",err) }
	entries,err:=fs.ReadDir(files,"migrations");if err!=nil{return err}
	var down string
	for _,entry:=range entries { if strings.HasSuffix(entry.Name(),".down.sql"){v,e:=migrationVersion(entry.Name());if e==nil&&v==version{down=entry.Name();break}} }
	if down==""{return fmt.Errorf("no down migration for version %d",version)}
	sql,err:=fs.ReadFile(files,"migrations/"+down);if err!=nil{return err}
	tx,err:=pool.Begin(ctx);if err!=nil{return err}
	if _,err=tx.Exec(ctx,string(sql));err==nil{_,err=tx.Exec(ctx,"DELETE FROM schema_migrations WHERE version=$1",version)}
	if err!=nil{_ = tx.Rollback(ctx);return fmt.Errorf("rollback migration %d: %w",version,err)}
	return tx.Commit(ctx)
}
func migrationVersion(name string)(int64,error){
	var version int64
	_,err:=fmt.Sscanf(strings.Split(name,"_")[0],"%d",&version)
	if err!=nil{return 0,fmt.Errorf("invalid migration filename %q",name)}
	return version,nil
}
