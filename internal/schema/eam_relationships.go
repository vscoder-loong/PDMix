package schema

import "fmt"

func (g Graph) validateEAMRelationships() []Issue {
	objects := make(map[string]Object, len(g.Objects))
	for _, object := range g.Objects {
		objects[object.ID] = object
	}
	var issues []Issue
	for _, relation := range g.Objects {
		if relation.Class != "Impact" && relation.Class != "Fulfillment" && relation.Class != "RoleAssociation" {
			continue
		}
		first, firstOK := objects[relation.Link("Object1")]
		second, secondOK := objects[relation.Link("Object2")]
		message := ""
		if !firstOK || !secondOK || first.ID == second.ID {
			message = "需要两个不同的企业架构对象作为端点"
		} else {
			switch relation.Class {
			case "Impact":
				if !isEAMPlan(first.Class) || !isEAMAsset(second.Class) {
					message = "影响关系需要以计划、项目或举措为起点，并连接到企业架构对象"
				}
			case "Fulfillment":
				if !isEAMPlan(first.Class) || second.Class != "Goal" {
					message = "目标达成关系需要连接计划、项目或举措与目标"
				}
			case "RoleAssociation":
				if !isEAMAsset(first.Class) || !isEAMRolePlayer(second.Class) {
					message = "角色关联需要连接企业架构对象与人员、组织单元或角色"
				}
			}
		}
		if message != "" {
			issues = append(issues, Issue{"error", fmt.Sprintf("%s %q：%s", relation.Class, relation.Name(), message), relation.ID})
		}
	}
	return issues
}

func (g Graph) validateEAMPeople() []Issue {
	objects := make(map[string]Object, len(g.Objects))
	for _, object := range g.Objects {
		objects[object.ID] = object
	}

	memberships := make(map[string]map[string]bool)
	var people, organizationUnits []Object
	for _, object := range g.Objects {
		switch object.Class {
		case "Person":
			people = append(people, object)
		case "OrganizationUnit":
			organizationUnits = append(organizationUnits, object)
			for _, member := range object.References["People"] {
				if objects[member.ID].Class != "Person" {
					continue
				}
				if memberships[member.ID] == nil {
					memberships[member.ID] = make(map[string]bool)
				}
				memberships[member.ID][object.ID] = true
			}
		}
	}

	var issues []Issue
	for _, person := range people {
		if len(memberships[person.ID]) == 0 {
			issues = append(issues, Issue{"error", fmt.Sprintf("人员 %q 必须属于一个组织单元", person.Name()), person.ID})
		}
		managerID := person.Link("Manager")
		if managerID == "" {
			continue
		}
		if managerID == person.ID {
			issues = append(issues, Issue{"error", fmt.Sprintf("人员 %q 不能担任自己的经理", person.Name()), person.ID})
			continue
		}
		if objects[managerID].Class != "Person" {
			issues = append(issues, Issue{"error", fmt.Sprintf("人员 %q 的经理必须是人员对象", person.Name()), person.ID})
			continue
		}
		sharesOrganization := false
		for organizationUnitID := range memberships[person.ID] {
			if memberships[managerID][organizationUnitID] {
				sharesOrganization = true
				break
			}
		}
		if !sharesOrganization {
			issues = append(issues, Issue{"error", fmt.Sprintf("人员 %q 的经理必须属于同一组织单元", person.Name()), person.ID})
		}
	}

	managerState := make(map[string]uint8, len(people))
	cycleFound := make(map[string]bool)
	for _, person := range people {
		path := make([]Object, 0)
		currentID := person.ID
		for {
			current := objects[currentID]
			if current.Class != "Person" || managerState[currentID] == 2 {
				break
			}
			if managerState[currentID] == 1 {
				if !cycleFound[currentID] {
					issues = append(issues, Issue{"error", fmt.Sprintf("人员 %q 的经理关系存在循环", current.Name()), currentID})
					cycleFound[currentID] = true
				}
				break
			}
			managerState[currentID] = 1
			path = append(path, current)
			managerID := current.Link("Manager")
			if managerID == "" || managerID == current.ID {
				break
			}
			currentID = managerID
		}
		for _, visited := range path {
			managerState[visited.ID] = 2
		}
	}

	for _, organizationUnit := range organizationUnits {
		managerID := organizationUnit.Link("Manager")
		if managerID != "" && !memberships[managerID][organizationUnit.ID] {
			issues = append(issues, Issue{"error", fmt.Sprintf("组织单元 %q 的经理必须列在本组织成员中", organizationUnit.Name()), organizationUnit.ID})
		}
	}
	return issues
}

func (g Graph) validateEAMInfrastructure() []Issue {
	objects := make(map[string]Object, len(g.Objects))
	for _, object := range g.Objects {
		objects[object.ID] = object
	}

	linked := make(map[string]bool)
	for _, object := range g.Objects {
		if from, to := object.graphEndpoints(); from != "" && to != "" {
			linked[from], linked[to] = true, true
		}
		parent := objects[object.ParentID]
		if parent.ID != "" && isEAMInfrastructureObject(object.Class) && isEAMInfrastructureObject(parent.Class) {
			linked[object.ID], linked[parent.ID] = true, true
		}
	}

	var issues []Issue
	for _, object := range g.Objects {
		switch object.Class {
		case "Network":
			if !linked[object.ID] {
				issues = append(issues, Issue{"error", fmt.Sprintf("网络 %q 必须连接到至少一个其他对象", object.Name()), object.ID})
			}
		case "SoftwareServer":
			parent := objects[object.ParentID]
			if parent.Class != "HardwareServer" && parent.Class != "Workstation" {
				issues = append(issues, Issue{"error", fmt.Sprintf("软件服务器 %q 必须部署到硬件服务器或工作站", object.Name()), object.ID})
			}
		}
	}
	return issues
}

func isEAMInfrastructureObject(class string) bool {
	return class == "Network" || class == "NetworkNode" || class == "HardwareServer" ||
		class == "SoftwareServer" || class == "Workstation" || class == "MobileDevice" ||
		class == "DeploymentInstance"
}

func isEAMPlan(class string) bool {
	return class == "Program" || class == "Project" || class == "Initiative" || class == "Phase"
}

func isEAMRolePlayer(class string) bool {
	return class == "Person" || class == "OrganizationUnit" || class == "Role"
}

func isEAMAsset(class string) bool {
	if class == "" || class == "Model" || class == "Package" || isEAMPlan(class) ||
		class == "Phase" || class == "Goal" || isEAMRolePlayer(class) {
		return false
	}
	for _, diagramClass := range []string{
		"OrganizationChartDiagram", "BusinessCommunicationDiagram", "ProcessMapDiagram", "CityPlanningDiagram",
		"ServiceOrientedDiagram", "ApplicationArchitectureDiagram", "TechnologyInfrastructureDiagram",
		"TimelineDiagram", "RoleAssociationDiagram",
	} {
		if class == diagramClass {
			return false
		}
	}
	return class != "Impact" && class != "Fulfillment" && class != "RoleAssociation"
}
