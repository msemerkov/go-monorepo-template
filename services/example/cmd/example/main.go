package main

import (
	"example.com/acme/pkg/service"
	"example.com/acme/services/example/internal/migrations"
)

func main() {
	service.Main(service.Spec{Name: "example", Migrations: migrations.FS})
}
