package cobra

import (
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/yusaanthya/raid-simulator/internal/config"
	"github.com/yusaanthya/raid-simulator/internal/raid"
)

var raidType string
var inputData string

var rootCmd = &cobra.Command{
	Use:   "raid_simulator",
	Short: "Simulate RAID 0, 1, 10, 5 and 6 in memory",
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version info",
	Run: func(cmd *cobra.Command, args []string) {
		logrus.Infof("Version: %s", config.Version)
	},
}

var raidCmd = &cobra.Command{
	Use:   "raid",
	Short: "Run RAID simulation (raid0, raid1, ...)",
	Run: func(cmd *cobra.Command, args []string) {
		if raidType == "" || inputData == "" {
			logrus.Error("Please provide --type and --data flags")
			return
		}
		raid.RunRAIDSimulation(raid.RaidType(raidType), inputData)
	},
}

func InitCLI() *cobra.Command {
	raidCmd.Flags().StringVar(&raidType, "type", "", "RAID type (e.g. raid0)")
	raidCmd.Flags().StringVar(&inputData, "data", "", "Input data to write into RAID")

	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(raidCmd)

	return rootCmd
}

func ExecuteCmd() error {

	return InitCLI().Execute()

}
