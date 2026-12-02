package config

import "testing"

func TestLoadDefaults(t *testing.T){
	cfg,err:=Load(func(string)string{return ""});if err!=nil{t.Fatal(err)}
	if cfg.HTTPAddr!=":8080"||cfg.ShutdownTimeout.String()!="10s"{t.Fatalf("unexpected defaults: %+v",cfg)}
	if cfg.DatabaseConfigured()||cfg.StorageConfigured(){t.Fatal("dependencies must be optional when unset")}
}
func TestLoadRejectsPartialStorageConfiguration(t *testing.T){
	values:=map[string]string{"GHIF_S3_ENDPOINT":"localhost:9000"}
	_,err:=Load(func(k string)string{return values[k]});if err==nil{t.Fatal("expected partial storage configuration to fail")}
}
func TestLoadStorageConfiguration(t *testing.T){
	values:=map[string]string{"GHIF_S3_ENDPOINT":"localhost:9000","GHIF_S3_ACCESS_KEY":"local","GHIF_S3_SECRET_KEY":"local-secret","GHIF_S3_USE_SSL":"true"}
	cfg,err:=Load(func(k string)string{return values[k]});if err!=nil{t.Fatal(err)}
	if !cfg.StorageConfigured()||!cfg.S3UseSSL{t.Fatalf("storage config not loaded: %+v",cfg)}
}
