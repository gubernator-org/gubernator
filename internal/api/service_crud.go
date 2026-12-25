package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/aqueducts"
	"github.com/gubernator-org/gubernator/internal/db"
)

// ServiceListHandler List Services.
// @Summary List Services
// @Description List all services
// @Tags services
// @Produce json
// @Success 200 {array} db.Service
// @Router /v1/service/ls [get]
func ServiceListHandler(c *gin.Context) {
	services := make([]db.Service, 0)
	if err := db.DB.Find(&services).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch services"})
		return
	}
	c.JSON(http.StatusOK, services)
}

// ServiceTasksHandler List Service Tasks.
// @Summary List Service Tasks
// @Description List tasks belonging to a service
// @Tags services
// @Produce json
// @Param id path string true "Service ID"
// @Success 200 {array} db.Task
// @Router /v1/service/{id}/tasks [get]
func ServiceTasksHandler(c *gin.Context) {
	id := c.Param("id")
	tasks := make([]db.Task, 0)
	if err := db.DB.Where("service_id = ?", id).Find(&tasks).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch tasks"})
		return
	}
	c.JSON(http.StatusOK, tasks)
}

// ServiceRmHandler Remove Service.
// @Summary Remove Service
// @Description Stop the containers of a service and delete it with its tasks
// @Tags services
// @Produce json
// @Param id path string true "Service ID"
// @Success 200 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /v1/service/{id} [delete]
func ServiceRmHandler(c *gin.Context) {
	id := c.Param("id")

	var svc db.Service
	if err := db.DB.First(&svc, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch service"})
		return
	}

	var tasks []db.Task
	if err := db.DB.Where("service_id = ?", id).Find(&tasks).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch tasks"})
		return
	}
	stopped := make(map[string]bool, len(tasks))
	stopServiceTasks(tasks, stopped)

	lateTasks, err := deleteService(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
			return
		}
		slog.Error("failed to delete service", "service", svc.Name, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete service"})
		return
	}
	// Replicas the watchdog added while the others were stopping.
	stopServiceTasks(lateTasks, stopped)

	aqueducts.GenerateAllAsync()

	c.JSON(http.StatusOK, gin.H{"message": "Service removed"})
}

// stopServiceTasks stops the tasks not yet in stopped. Like stack removal it is
// best effort, so an unreachable node does not make a service impossible to remove.
func stopServiceTasks(tasks []db.Task, stopped map[string]bool) {
	for _, task := range tasks {
		if stopped[task.ID] {
			continue
		}
		stopped[task.ID] = true
		if err := stopTaskOnNode(task); err != nil {
			slog.Warn("failed to stop task of removed service", "task", task.ID, "node", task.NodeID, "err", err)
		}
	}
}

// deleteService deletes a service and its task rows, returning the deleted tasks.
func deleteService(id string) ([]db.Task, error) {
	// Wait out a reconcile pass that may still be scheduling from a stale service list.
	reconcileMu.Lock()
	defer reconcileMu.Unlock()

	var tasks []db.Task
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		// Write first so the deferred transaction takes the write lock up front.
		res := tx.Where("id = ?", id).Delete(&db.Service{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := tx.Where("service_id = ?", id).Find(&tasks).Error; err != nil {
			return err
		}
		return tx.Where("service_id = ?", id).Delete(&db.Task{}).Error
	})
	return tasks, err
}

type ScaleRequest struct {
	Replicas int `json:"replicas" minimum:"1"`
}

// ServiceScaleHandler Scale Service.
// @Summary Scale Service
// @Description Update the replicas of a service
// @Tags services
// @Accept json
// @Produce json
// @Param id path string true "Service ID"
// @Param request body ScaleRequest true "Replicas Update"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /v1/service/{id}/scale [post]
func ServiceScaleHandler(c *gin.Context) {
	id := c.Param("id")
	var req ScaleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// The watchdog and autoscaler read a count <= 0 as 1, so zero cannot be honoured.
	if req.Replicas < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "replicas must be at least 1; to stop the workload, stop its stack (gbnt stack stop)"})
		return
	}

	var svc db.Service
	if err := db.DB.First(&svc, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		return
	}

	// Only the target is stored; the watchdog converges the tasks on its next pass.
	if err := db.DB.Model(&svc).Update("desired_replicas", req.Replicas).Error; err != nil {
		slog.Error("failed to scale service", "service", svc.Name, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update service replicas"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Service scaled to " + strconv.Itoa(req.Replicas)})
}
