package methods

import "github.com/sirupsen/logrus"

// SetLogLevel sets the log level by name; invalid names fall back to warn
func SetLogLevel(desiredLogLevel string) {
	level, err := logrus.ParseLevel(desiredLogLevel)
	if err != nil {
		level = logrus.WarnLevel
	}
	logrus.SetLevel(level)
}
