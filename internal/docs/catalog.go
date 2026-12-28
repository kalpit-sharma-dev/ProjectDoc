package docs

type Artifact struct {
	File  string
	Title string
	Phase string
	Query string
}

func Package() []Artifact {
	return []Artifact{
		{File: "README.md", Title: "Project documentation index", Phase: "14-final", Query: "project purpose entry point how to run"},
		{File: "PROJECT_OVERVIEW.md", Title: "Project overview", Phase: "2-overview", Query: "business purpose features main workflow"},
		{File: "PROJECT_INVENTORY.md", Title: "Project inventory", Phase: "1-discovery", Query: "directory structure languages dependencies configuration"},
		{File: "FUNCTIONAL_SPECIFICATIONS.md", Title: "Functional specifications", Phase: "2-overview", Query: "features workflows validation business rules inputs outputs"},
		{File: "NON_FUNCTIONAL_REQUIREMENTS.md", Title: "Non-functional requirements", Phase: "2-overview", Query: "performance security reliability scalability constraints"},
		{File: "HLD.md", Title: "High-level design", Phase: "3-hld", Query: "architecture components services communication deployment"},
		{File: "LLD.md", Title: "Low-level design", Phase: "4-lld", Query: "functions classes modules interfaces internal processing"},
		{File: "CODE_EXECUTION_FLOW.md", Title: "Code execution flow", Phase: "5-flow", Query: "main entry request handler call sequence"},
		{File: "DATA_FLOW.md", Title: "Data flow analysis", Phase: "6-data", Query: "request payload transform persist response data flow"},
		{File: "DATABASE_DESIGN.md", Title: "Database and storage design", Phase: "7-database", Query: "database schema sql repository migration table"},
		{File: "API_DOCUMENTATION.md", Title: "API documentation", Phase: "8-api", Query: "http route endpoint request response handler"},
		{File: "INTEGRATION_DOCUMENTATION.md", Title: "Integration documentation", Phase: "8-api", Query: "external api client queue integration webhook"},
		{File: "INFRASTRUCTURE_AND_DEPLOYMENT.md", Title: "Infrastructure and deployment", Phase: "9-infra", Query: "docker kubernetes ci deploy environment"},
		{File: "ERROR_HANDLING_AND_RESILIENCE.md", Title: "Error handling and resilience", Phase: "10-errors", Query: "error retry timeout panic recover failure"},
		{File: "SECURITY_ANALYSIS.md", Title: "Security analysis", Phase: "11-security", Query: "authentication authorization secret validation injection"},
		{File: "TESTING_DOCUMENTATION.md", Title: "Testing documentation", Phase: "12-testing", Query: "unit test integration test fixture mock"},
		{File: "PERFORMANCE_AND_SCALABILITY.md", Title: "Performance and scalability", Phase: "13-performance", Query: "performance bottleneck concurrency cache query"},
		{File: "DESIGN_DECISIONS.md", Title: "Design decisions", Phase: "14-final", Query: "design pattern architecture choice module boundary"},
		{File: "TECHNICAL_DEBT_AND_RECOMMENDATIONS.md", Title: "Technical debt and recommendations", Phase: "14-final", Query: "todo fixme hack limitation missing test"},
		{File: "GLOSSARY.md", Title: "Glossary", Phase: "14-final", Query: "domain terms module names business vocabulary"},
		{File: "TRACEABILITY.md", Title: "Traceability matrix", Phase: "14-final", Query: "feature module function api database test"},
		{File: "ANALYSIS_STATUS.md", Title: "Analysis status", Phase: "14-final", Query: "inventory discovery phases"},
	}
}

func Diagrams() []string {
	return []string{
		"diagrams/system-context.mmd",
		"diagrams/hld-architecture.mmd",
		"diagrams/component-architecture.mmd",
		"diagrams/module-dependencies.mmd",
		"diagrams/sequence-main-flow.mmd",
		"diagrams/data-flow.mmd",
		"diagrams/database-er.mmd",
		"diagrams/class-diagram.mmd",
		"diagrams/deployment.mmd",
		"diagrams/state-machine.mmd",
		"diagrams/business-workflow.mmd",
	}
}
