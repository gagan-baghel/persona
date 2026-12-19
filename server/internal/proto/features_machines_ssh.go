package proto

// FeatureMachinesSSH offers SSH connection testing and registration from Machines.
const FeatureMachinesSSH = "machines_ssh"

func init() { Features = append(Features, FeatureMachinesSSH) }
