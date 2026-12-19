package main

import (
	"github.com/Paymos-labs/steampipe-plugin-paymos/paymos"
	"github.com/turbot/steampipe-plugin-sdk/v6/plugin"
)

func main() {
	plugin.Serve(&plugin.ServeOpts{
		PluginFunc: paymos.Plugin,
	})
}
