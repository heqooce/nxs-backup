package list_backups

import (
	"errors"
	"fmt"
	"github.com/fatih/color"

	"github.com/nixys/nxs-backup/interfaces"
	"github.com/nixys/nxs-backup/misc"
	"github.com/nixys/nxs-backup/modules/logger"
)

type Opts struct {
	Events   chan logger.LogRecord
	JobName  string
	InitErr  error
	Done     chan error
	FileJobs interfaces.Jobs
	DBJobs   interfaces.Jobs
	ExtJobs  interfaces.Jobs
	Jobs     map[string]interfaces.Job
}

type listBackups struct {
	events   chan logger.LogRecord
	jobName  string
	initErr  error
	done     chan error
	fileJobs interfaces.Jobs
	dbJobs   interfaces.Jobs
	extJobs  interfaces.Jobs
	jobs     map[string]interfaces.Job
}

type treeElement struct {
	name     string
	children []treeElement
}

var (
	bold       = color.New(color.Bold)
	italic     = color.New(color.Italic)
	italicBold = color.New(color.Italic, color.Bold)
)

func Init(o Opts) *listBackups {
	return &listBackups{
		events:   o.Events,
		jobName:  o.JobName,
		initErr:  o.InitErr,
		done:     o.Done,
		fileJobs: o.FileJobs,
		dbJobs:   o.DBJobs,
		extJobs:  o.ExtJobs,
		jobs:     o.Jobs,
	}
}

func (lb *listBackups) Run() {
	var err error
	var errs error

	defer func() {
		lb.done <- err
	}()

	if lb.initErr != nil {
		color.HiRed("[WARNING!] Backup plan initialised with errors:")
		fmt.Println(lb.initErr)
	}

	if lb.jobName == "external" || lb.jobName == "all" {
		err := lb.printBackups("External", lb.extJobs)
		errs = errors.Join(errs, err)
	}
	if lb.jobName == "databases" || lb.jobName == "all" {
		err := lb.printBackups("Database", lb.dbJobs)
		errs = errors.Join(errs, err)
	}
	if lb.jobName == "files" || lb.jobName == "all" {
		err := lb.printBackups("File", lb.fileJobs)
		errs = errors.Join(errs, err)
	}
	if job, ok := lb.jobs[lb.jobName]; ok {
		err := lb.printBackups("", interfaces.Jobs{job})
		errs = errors.Join(errs, err)
	}
	if errs != nil {
		color.HiRed("[WARNING!] Execution finished with errors.")
		err = misc.ErrExecution
	}
}

func (lb *listBackups) printBackups(bType string, jobs interfaces.Jobs) (err error) {
	var backupsTree []treeElement

	if len(bType) > 0 && len(jobs) > 0 {
		bold.Printf("%s backup jobs\n", bType)
	}

	for _, job := range jobs {
		var jobTargets []treeElement
		jt := job.ListBackups()
		for tName, tOnSt := range jt {
			jobTargetSts := make([]treeElement, 0, len(tOnSt))
			for st, tFiles := range tOnSt {
				jobTargetStFiles := make([]treeElement, 0, len(tFiles.List))
				for _, f := range tFiles.List {
					jobTargetStFiles = append(jobTargetStFiles, treeElement{name: f})
				}
				if tFiles.ListErr != nil {
					jobTargetStFiles = append(jobTargetStFiles, treeElement{name: tFiles.ListErr.Error()})
					if lb.events != nil {
						lb.events <- logger.Log(job.GetName(), st).Errorf("Check backup storage: %v", tFiles.ListErr)
					}
					err = misc.ErrExecution
				}

				jobTargetSts = append(jobTargetSts, treeElement{
					name:     st,
					children: jobTargetStFiles,
				})
			}
			jobTargets = append(jobTargets, treeElement{
				name:     tName,
				children: jobTargetSts,
			})
		}
		backupsTree = append(backupsTree, treeElement{
			name:     job.GetName(),
			children: jobTargets,
		})
	}

	if len(bType) == 0 && len(jobs) == 1 {
		italicBold.Printf("%s backup job\n", jobs[0].GetName())
		printTree(backupsTree[0].children, "", 1)
	} else {
		printTree(backupsTree, "", 0)
	}

	return
}

func printTree(elements []treeElement, prefix string, lvl int) {
	for i, e := range elements {
		if i == len(elements)-1 {
			fmt.Print(prefix + "└── ")
			printlnWithLevel(lvl, e.name)
			printTree(e.children, prefix+"    ", lvl+1)
		} else {
			fmt.Print(prefix + "├── ")
			printlnWithLevel(lvl, e.name)
			printTree(e.children, prefix+"│   ", lvl+1)
		}
	}
}

func printlnWithLevel(level int, msg string) {
	switch level {
	case 0:
		italicBold.Println(msg)
	case 1:
		bold.Println(msg)
	case 2:
		italic.Println(msg)
	default:
		fmt.Println(msg)
	}
}
