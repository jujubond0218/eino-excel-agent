/*
 * Copyright 2025 CloudWeGo Authors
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
 */

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino-ext/components/tool/commandline"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/jujubond0218/eino-excel-agent/utils"
)

var readFileToolInfo = &schema.ToolInfo{
	Name: "read_file",
	Desc: `This tool is used for reading file content, with parameters including the file path, starting line, and the number of lines to read. Content will be truncated if it is too long.  
For xlsx files, each sheet's information will be returned sequentially upon a single call. If multiple sheets' information is needed, only one call is required. The call will return the headers, merged cell information, and the first n_rows of data for each sheet.`,
	ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
		"path": {
			Type:     schema.String,
			Desc:     "file absolute path",
			Required: true,
		},
		"start_row": {
			Type: schema.Integer,
			Desc: "The starting line defaults to 1, meaning reading begins from the first line.",
		},
		"n_rows": {
			Type: schema.Integer,
			Desc: "Number of rows to read, -1 means reading from start_row to the end of the file, default is 100 rows. For xlsx, xls, and xlsm files, the default is 10 rows.",
		},
	}),
}

func NewReadFileTool(op commandline.Operator) tool.InvokableTool {
	return &readFile{op: op}
}

type readFile struct {
	op commandline.Operator
}

func (r *readFile) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return readFileToolInfo, nil
}

type readFileInput struct {
	Path     string `json:"path"`
	StartRow int    `json:"start_row"`
	NRows    int    `json:"n_rows"`
}

func (r *readFile) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	input := &readFileInput{}
	err := json.Unmarshal([]byte(argumentsInJSON), input)
	if err != nil {
		return "", err
	}
	if input.Path == "" {
		return "path can not be empty", nil
	}
	startIndex, endIndex, readToEnd, err := readFileRange(input.StartRow, input.NRows)
	if err != nil {
		return "", err
	}
	var condition string
	if readToEnd {
		condition = fmt.Sprintf("idx >= %d", startIndex)
	} else {
		condition = fmt.Sprintf("%d <= idx < %d", startIndex, endIndex)
	}
	o := tool.GetImplSpecificOptions(&options{op: r.op})
	cmd := fmt.Sprintf("python3 -c \"import sys; lines = (line for idx, line in enumerate(open(sys.argv[1], encoding='utf-8')) if %s); print(''.join(lines))\" %s",
		condition, input.Path)
	content, err := o.op.RunCommand(ctx, []string{cmd})
	if err != nil {
		if strings.HasPrefix(err.Error(), "internal error") {
			return err.Error(), nil
		}
		return "", err
	}
	return utils.FormatCommandOutput(content), nil
}

func readFileRange(startRow, nRows int) (startIndex, endIndex int, readToEnd bool, err error) {
	if startRow <= 0 {
		startRow = 1
	}
	if nRows == 0 {
		nRows = 100
	}
	if nRows < -1 {
		return 0, 0, false, fmt.Errorf("n_rows must be -1 or a positive integer")
	}

	startIndex = startRow - 1
	if nRows == -1 {
		return startIndex, 0, true, nil
	}
	return startIndex, startIndex + nRows, false, nil
}
