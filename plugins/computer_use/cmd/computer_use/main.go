package main

import (
	"fmt"
	"log"
	"os"

	computeruse "ada_chat/computer_use"
)

const version = "0.1.0"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Printf("computer_use %s\n", version)
		return
	}
	if err := computeruse.RunWorker(os.Stdin, os.Stdout); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
