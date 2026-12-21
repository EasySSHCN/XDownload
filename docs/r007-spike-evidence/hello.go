package main

import "C"

import "fmt"

//export XdHello
func XdHello() *C.char {
	return C.CString(fmt.Sprintf("pong-%d", 7))
}

//export XdAdd
func XdAdd(a, b C.int) C.int {
	return a + b
}

func main() {}