/*
 *
 * Copyright 2024 ASJARD authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 */

// protoc-gen-go-json is a plugin for the Google protocol buffer compiler that
// generates JSON encoders and decoders for proto3 messages. Install it by
// building this program and making it accessible within your PATH with the name:
//
//	protoc-gen-go-json
//
// The 'go-json' suffix becomes part of the argument for the protocol compiler,
// such that it can be invoked as:
//
//	protoc --go-json_out=. path/to/file.proto
//
// The output is written to path/to/file_json.pb.go. The generated code
// implements xprotojson.JSONCodec and is semantically equivalent to protojson
// for proto3. Nested generated messages call AppendJSON/DecodeJSON directly;
// google.protobuf well-known types fall back to protojson.
package main

import (
	"flag"
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/types/pluginpb"
)

const (
	version = "1.0.0"
	name    = "protoc-gen-go-json"
)

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("%s %v\n", name, version)
		return
	}

	protogen.Options{}.Run(func(gen *protogen.Plugin) error {
		gen.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)
		for _, f := range gen.Files {
			if !f.Generate {
				continue
			}
			generateFile(gen, f)
		}
		return nil
	})
}
