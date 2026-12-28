package main

import (
	"os"

	"github.com/sirupsen/logrus"
	"github.com/yusaanthya/raid-simulator/internal/cobra"
	"github.com/yusaanthya/raid-simulator/internal/config"
	"github.com/yusaanthya/raid-simulator/internal/logger"
)

func main() {

	if err := logger.InitLogger(config.LogLevelInfo); err != nil {
		logrus.Fatalf(("Error initializing Logger : %v"), err)
	}

	if err := cobra.ExecuteCmd(); err != nil {
		logrus.Fatalf("Error executing command: %v", err)
		os.Exit(1)
	}

}
