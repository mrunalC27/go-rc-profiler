package main

import (
	"runtimeconditions.io/x/rc/common"
	"runtimeconditions.io/x/rc/env"
)

// The workload depends on a Redis cache whose URL comes from REDIS_URL.
func init() {
	_ = common.Cache(
		common.KeyValue{Engine: &[]common.KeyValueEngine{common.KeyValueEngineRedis}[0]},
		env.KeyValueConfiguration{
			Env: env.KeyValueConfigurationEnv{
				{Name: "REDIS_URL", Property: env.KeyValueConfigurationEnvPropertyUrl},
			},
		},
	)
}

func main() {}
