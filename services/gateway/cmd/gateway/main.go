package main

import (
	"example.com/acme/pkg/config"
	"example.com/acme/pkg/service"
	"example.com/acme/services/gateway/internal/api"
)

func main() {
	service.Main(service.Spec{Name: config.Gateway, Routes: api.Routes})
}
