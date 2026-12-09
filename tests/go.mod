module github.com/oneadto00/dropdrop/tests

go 1.26.0

require github.com/oneadto00/dropdrop/core v0.0.0

require (
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/oneadto00/dropdrop/core => ../core
